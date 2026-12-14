package vault

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// FileEntry describes one file or folder in the personal vault.
type FileEntry struct {
	Path    string `json:"path"`
	Size    int64  `json:"size"`
	ModTime string `json:"modTime"`
	IsDir   bool   `json:"isDir"`
}

// NormalizeRelPath validates and normalizes a vault-relative slash path.
// Rejects empty paths, absolute paths, traversal, NUL bytes, and hidden dot-segments.
func NormalizeRelPath(raw string) (string, error) {
	cleaned := strings.TrimSpace(strings.ReplaceAll(raw, `\`, "/"))
	if cleaned == "" {
		return "", errors.New("vault path is required")
	}
	if strings.ContainsRune(cleaned, 0) {
		return "", errors.New("invalid NUL byte in path")
	}
	if strings.HasPrefix(cleaned, "/") {
		return "", fmt.Errorf("vault path %q must be relative", raw)
	}
	norm := path.Clean(cleaned)
	if norm == "." || norm == ".." || strings.HasPrefix(norm, "../") {
		return "", fmt.Errorf("invalid vault path traversal %q", raw)
	}
	for _, seg := range strings.Split(norm, "/") {
		if seg == "" || seg == "." || seg == ".." {
			return "", fmt.Errorf("invalid vault path segment in %q", raw)
		}
		if strings.HasPrefix(seg, ".") {
			return "", fmt.Errorf("hidden dot-segment %q is not accessible", seg)
		}
	}
	return norm, nil
}

// ResolveJailedPath validates normRel and ensures even through symlinks the resolved path stays inside root.
func ResolveJailedPath(root, rel string) (absPath, normRel string, err error) {
	if strings.TrimSpace(root) == "" {
		return "", "", errors.New("vault root directory is not configured")
	}
	normRel, err = NormalizeRelPath(rel)
	if err != nil {
		return "", "", err
	}
	absRoot, err := filepath.Abs(root)
	if err != nil {
		return "", "", err
	}
	realRoot := absRoot
	if evalRoot, rErr := filepath.EvalSymlinks(absRoot); rErr == nil {
		realRoot = evalRoot
	} else if !errors.Is(rErr, os.ErrNotExist) {
		return "", "", rErr
	}

	target := filepath.Join(absRoot, filepath.FromSlash(normRel))
	if err := ensureWithinRoot(realRoot, target); err != nil {
		return "", "", err
	}
	return filepath.Join(realRoot, filepath.FromSlash(normRel)), normRel, nil
}

func ensureWithinRoot(realRoot, target string) error {
	// Walk upward until we hit an existing filesystem node so we catch symlinked parent dirs too.
	cur := target
	var suffixParts []string
	for {
		info, err := os.Lstat(cur)
		if err == nil {
			if info.Mode()&os.ModeSymlink != 0 {
				resolved, sErr := filepath.EvalSymlinks(cur)
				if sErr != nil {
					return fmt.Errorf("symlink target cannot be resolved: %w", sErr)
				}
				cur = resolved
			} else if resolved, rErr := filepath.EvalSymlinks(cur); rErr == nil {
				cur = resolved
			}
			fullResolved := cur
			for i := len(suffixParts) - 1; i >= 0; i-- {
				fullResolved = filepath.Join(fullResolved, suffixParts[i])
			}
			rel, rErr := filepath.Rel(realRoot, fullResolved)
			if rErr != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
				return fmt.Errorf("path escapes vault root")
			}
			return nil
		}
		if !errors.Is(err, os.ErrNotExist) {
			return err
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			break
		}
		suffixParts = append(suffixParts, filepath.Base(cur))
		cur = parent
	}
	return errors.New("vault root does not exist")
}

// IsAutoWritable reports whether normRel falls inside one of the autoWriteDirs prefixes.
func IsAutoWritable(normRel string, autoWriteDirs []string) bool {
	if len(autoWriteDirs) == 0 {
		return false
	}
	norm := strings.Trim(strings.ReplaceAll(normRel, `\`, "/"), "/")
	if norm == "" {
		return false
	}
	for _, rawDir := range autoWriteDirs {
		dir := strings.Trim(strings.ReplaceAll(strings.TrimSpace(rawDir), `\`, "/"), "/")
		if dir == "" {
			continue
		}
		if dir == "*" {
			return true
		}
		if norm == dir || strings.HasPrefix(norm, dir+"/") {
			return true
		}
	}
	return false
}

// ListFiles lists non-hidden files inside root, optionally scoped to a relative prefix.
func ListFiles(root, prefix string, limit int) ([]FileEntry, error) {
	if strings.TrimSpace(root) == "" {
		return nil, errors.New("vault root directory is not configured")
	}
	if limit <= 0 {
		limit = 200
	}
	if limit > 1000 {
		limit = 1000
	}
	startDir := root
	relBase := root
	if evalRoot, rErr := filepath.EvalSymlinks(root); rErr == nil {
		relBase = evalRoot
		startDir = evalRoot
	}
	var normPrefix string
	if strings.TrimSpace(prefix) != "" {
		var err error
		startDir, normPrefix, err = ResolveJailedPath(root, prefix)
		if err != nil {
			return nil, err
		}
	}
	info, err := os.Stat(startDir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return []FileEntry{}, nil
		}
		return nil, err
	}
	if !info.IsDir() {
		rel := normPrefix
		if rel == "" {
			rel = filepath.ToSlash(filepath.Base(startDir))
		}
		return []FileEntry{{
			Path:    rel,
			Size:    info.Size(),
			ModTime: info.ModTime().UTC().Format(time.RFC3339),
		}}, nil
	}

	var entries []FileEntry
	stopErr := errors.New("limit reached")
	walkErr := filepath.WalkDir(startDir, func(p string, d fs.DirEntry, wErr error) error {
		if wErr != nil {
			return nil
		}
		name := d.Name()
		if p != startDir && strings.HasPrefix(name, ".") {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if d.Type()&os.ModeSymlink != 0 {
			// Never follow symlinks escaping the vault during listing.
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if p == startDir {
			return nil
		}
		rel, rErr := filepath.Rel(relBase, p)
		if rErr != nil {
			return nil
		}
		if d.IsDir() {
			return nil
		}
		fi, iErr := d.Info()
		if iErr != nil {
			return nil
		}
		entries = append(entries, FileEntry{
			Path:    filepath.ToSlash(rel),
			Size:    fi.Size(),
			ModTime: fi.ModTime().UTC().Format(time.RFC3339),
			IsDir:   false,
		})
		if len(entries) >= limit {
			return stopErr
		}
		return nil
	})
	if walkErr != nil && !errors.Is(walkErr, stopErr) {
		return nil, walkErr
	}
	sort.Slice(entries, func(i, j int) bool {
		return entries[i].Path < entries[j].Path
	})
	return entries, nil
}

// ReadFile reads up to maxBytes of a jailed file from the vault.
func ReadFile(root, rel string, maxBytes int) (normRel, content string, truncated bool, err error) {
	if maxBytes <= 0 {
		maxBytes = 64 * 1024
	}
	abs, normRel, err := ResolveJailedPath(root, rel)
	if err != nil {
		return "", "", false, err
	}
	info, err := os.Stat(abs)
	if err != nil {
		return "", "", false, err
	}
	if info.IsDir() {
		return "", "", false, fmt.Errorf("%q is a directory", normRel)
	}
	f, err := os.Open(abs)
	if err != nil {
		return "", "", false, err
	}
	defer func() { _ = f.Close() }()
	buf, rErr := io.ReadAll(io.LimitReader(f, int64(maxBytes)+1))
	if rErr != nil {
		return "", "", false, rErr
	}
	if len(buf) > maxBytes {
		truncated = true
		buf = buf[:maxBytes]
	}
	return normRel, string(buf), truncated, nil
}

// WriteFile atomically writes content to a jailed file in the vault.
func WriteFile(root, rel, content string) (normRel string, err error) {
	abs, normRel, err := ResolveJailedPath(root, rel)
	if err != nil {
		return "", err
	}
	if err := os.MkdirAll(filepath.Dir(abs), 0o755); err != nil {
		return "", err
	}
	// Re-check symlink containment after creating parent directories.
	if abs, normRel, err = ResolveJailedPath(root, normRel); err != nil {
		return "", err
	}
	tmp, err := os.CreateTemp(filepath.Dir(abs), ".bigboi-vault-*.tmp")
	if err != nil {
		return "", err
	}
	tmpName := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpName)
		}
	}()
	if _, err := tmp.WriteString(content); err != nil {
		_ = tmp.Close()
		return "", err
	}
	if err := tmp.Chmod(0o644); err != nil {
		_ = tmp.Close()
		return "", err
	}
	if err := tmp.Close(); err != nil {
		return "", err
	}
	if err := os.Rename(tmpName, abs); err != nil {
		return "", err
	}
	cleanup = false
	return normRel, nil
}

// AppendFile appends content to a jailed vault file, creating it if absent.
func AppendFile(root, rel, content string) (normRel string, err error) {
	abs, normRel, err := ResolveJailedPath(root, rel)
	if err != nil {
		return "", err
	}
	existing := ""
	if raw, rErr := os.ReadFile(abs); rErr == nil {
		existing = string(raw)
	} else if !errors.Is(rErr, os.ErrNotExist) {
		return "", rErr
	}
	next := existing
	if next != "" && !strings.HasSuffix(next, "\n") && content != "" && !strings.HasPrefix(content, "\n") {
		next += "\n"
	}
	next += content
	return WriteFile(root, normRel, next)
}

// DeleteFile deletes a regular jailed file inside the vault.
func DeleteFile(root, rel string) (normRel string, err error) {
	abs, normRel, err := ResolveJailedPath(root, rel)
	if err != nil {
		return "", err
	}
	info, err := os.Lstat(abs)
	if err != nil {
		return "", err
	}
	if info.IsDir() {
		return "", fmt.Errorf("cannot delete directory %q", normRel)
	}
	if err := os.Remove(abs); err != nil {
		return "", err
	}
	return normRel, nil
}

// MoveFile atomically moves/renames a jailed file within root.
func MoveFile(root, srcRel, dstRel string, overwrite bool) (normSrc, normDst string, err error) {
	absSrc, normSrc, err := ResolveJailedPath(root, srcRel)
	if err != nil {
		return "", "", err
	}
	info, err := os.Lstat(absSrc)
	if err != nil {
		return "", "", err
	}
	if info.IsDir() {
		return "", "", fmt.Errorf("cannot move directory %q", normSrc)
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return "", "", fmt.Errorf("cannot move symlink %q", normSrc)
	}
	absDst, normDst, err := ResolveJailedPath(root, dstRel)
	if err != nil {
		return "", "", err
	}
	if normSrc == normDst {
		return normSrc, normDst, nil
	}
	if !overwrite {
		if _, statErr := os.Lstat(absDst); statErr == nil {
			return "", "", fmt.Errorf("destination %q already exists", normDst)
		} else if !errors.Is(statErr, os.ErrNotExist) {
			return "", "", statErr
		}
	}
	if err := os.MkdirAll(filepath.Dir(absDst), 0o755); err != nil {
		return "", "", err
	}
	if absDst, normDst, err = ResolveJailedPath(root, normDst); err != nil {
		return "", "", err
	}
	if err := renameOrCopyFile(absSrc, absDst); err != nil {
		return "", "", err
	}
	return normSrc, normDst, nil
}

const inboxArchiveDirName = ".bigboi-inbox-archive"

func resolveInternalArchivePath(root, archiveRel string) (string, string, error) {
	if strings.TrimSpace(root) == "" {
		return "", "", errors.New("vault root directory is not configured")
	}
	cleaned := strings.TrimSpace(strings.ReplaceAll(archiveRel, `\`, "/"))
	norm := path.Clean(cleaned)
	if !strings.HasPrefix(norm, inboxArchiveDirName+"/") {
		return "", "", fmt.Errorf("invalid internal archive path %q", archiveRel)
	}
	for _, seg := range strings.Split(strings.TrimPrefix(norm, inboxArchiveDirName+"/"), "/") {
		if seg == "" || seg == "." || seg == ".." || strings.HasPrefix(seg, ".") {
			return "", "", fmt.Errorf("invalid archive path segment %q", seg)
		}
	}
	absRoot, err := filepath.Abs(root)
	if err != nil {
		return "", "", err
	}
	realRoot := absRoot
	if evalRoot, rErr := filepath.EvalSymlinks(absRoot); rErr == nil {
		realRoot = evalRoot
	} else if !errors.Is(rErr, os.ErrNotExist) {
		return "", "", rErr
	}
	target := filepath.Join(realRoot, filepath.FromSlash(norm))
	if err := ensureWithinRoot(realRoot, target); err != nil {
		return "", "", err
	}
	return target, norm, nil
}

// ArchiveInboxFile moves a processed Inbox file into the hidden lossless archive folder.
func ArchiveInboxFile(root, srcRel, runID string, now time.Time) (archiveRel string, err error) {
	absSrc, normSrc, err := ResolveJailedPath(root, srcRel)
	if err != nil {
		return "", err
	}
	info, err := os.Lstat(absSrc)
	if err != nil {
		return "", err
	}
	if info.IsDir() {
		return "", fmt.Errorf("cannot archive directory %q", normSrc)
	}
	if now.IsZero() {
		now = time.Now().UTC()
	}
	monthDir := now.UTC().Format("2006-01")
	base := filepath.Base(normSrc)
	safeRunID := strings.Map(func(r rune) rune {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '-' || r == '_' {
			return r
		}
		return '-'
	}, strings.TrimSpace(runID))
	if safeRunID == "" {
		safeRunID = fmt.Sprintf("%d", now.UTC().UnixNano())
	}
	relArchive := path.Join(inboxArchiveDirName, monthDir, safeRunID+"-"+base)
	absDst, normDst, err := resolveInternalArchivePath(root, relArchive)
	if err != nil {
		return "", err
	}
	if err := os.MkdirAll(filepath.Dir(absDst), 0o755); err != nil {
		return "", err
	}
	if absDst, normDst, err = resolveInternalArchivePath(root, normDst); err != nil {
		return "", err
	}
	if err := renameOrCopyFile(absSrc, absDst); err != nil {
		return "", err
	}
	return normDst, nil
}

// RestoreArchivedFile restores an archived Inbox file back to its original vault-relative path.
func RestoreArchivedFile(root, archiveRel, dstRel string) (normDst string, err error) {
	absSrc, _, err := resolveInternalArchivePath(root, archiveRel)
	if err != nil {
		return "", err
	}
	if _, err := os.Lstat(absSrc); err != nil {
		return "", err
	}
	absDst, normDst, err := ResolveJailedPath(root, dstRel)
	if err != nil {
		return "", err
	}
	if err := os.MkdirAll(filepath.Dir(absDst), 0o755); err != nil {
		return "", err
	}
	if absDst, normDst, err = ResolveJailedPath(root, normDst); err != nil {
		return "", err
	}
	if err := renameOrCopyFile(absSrc, absDst); err != nil {
		return "", err
	}
	return normDst, nil
}

func renameOrCopyFile(absSrc, absDst string) error {
	if err := os.Rename(absSrc, absDst); err == nil {
		return nil
	}
	data, err := os.ReadFile(absSrc)
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(absDst), ".bigboi-move-*.tmp")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpName)
		}
	}()
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Chmod(0o644); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpName, absDst); err != nil {
		return err
	}
	cleanup = false
	return os.Remove(absSrc)
}
