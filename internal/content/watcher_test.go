package content

import (
	"context"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

func TestVaultWatcherDebouncesAndRoutesChanges(t *testing.T) {
	tmpDir := t.TempDir()
	draftsDir := filepath.Join(tmpDir, "drafts")
	mediaDir := filepath.Join(tmpDir, "media")
	docsDir := filepath.Join(tmpDir, "docs")
	for _, dir := range []string{draftsDir, mediaDir, docsDir} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}

	var (
		mu      sync.Mutex
		batches []VaultChangeSet
	)
	gotBatchCh := make(chan VaultChangeSet, 10)

	w, err := NewVaultWatcher(VaultWatcherConfig{
		DraftsDir:        draftsDir,
		MediaDir:         mediaDir,
		DocsDir:          docsDir,
		Debounce:         60 * time.Millisecond,
		FallbackInterval: -1,
		OnSync: func(_ context.Context, changes VaultChangeSet) {
			mu.Lock()
			batches = append(batches, changes)
			mu.Unlock()
			gotBatchCh <- changes
		},
	})
	if err != nil {
		t.Fatalf("NewVaultWatcher: %v", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() {
		done <- w.Run(ctx)
	}()

	// Rapid edits in draftsDir should coalesce into a single Drafts=true sync.
	draftFile := filepath.Join(draftsDir, "note.md")
	if err := os.WriteFile(draftFile, []byte("# Draft 1"), 0o644); err != nil {
		t.Fatal(err)
	}
	time.Sleep(15 * time.Millisecond)
	if err := os.WriteFile(draftFile, []byte("# Draft 2"), 0o644); err != nil {
		t.Fatal(err)
	}

	select {
	case b := <-gotBatchCh:
		if !b.Drafts || b.Media || b.Docs {
			t.Fatalf("expected only Drafts=true, got %+v", b)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for drafts sync batch")
	}

	// Hidden and temporary files must be ignored.
	if err := os.MkdirAll(filepath.Join(draftsDir, ".obsidian"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(draftsDir, ".obsidian", "workspace.json"), []byte("{}"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(draftsDir, "note.md.1234.tmp"), []byte("tmp"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(draftsDir, ".DS_Store"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	select {
	case b := <-gotBatchCh:
		t.Fatalf("expected hidden/temp files to be ignored, got %+v", b)
	case <-time.After(180 * time.Millisecond):
	}

	// Creating a new subdirectory inside mediaDir and writing a markdown review must trigger Media=true.
	subMediaDir := filepath.Join(mediaDir, "Movies")
	if err := os.MkdirAll(subMediaDir, 0o755); err != nil {
		t.Fatal(err)
	}
	time.Sleep(30 * time.Millisecond)
	if err := os.WriteFile(filepath.Join(subMediaDir, "Dune.md"), []byte("---\ntags: [Movie]\n---\nGreat."), 0o644); err != nil {
		t.Fatal(err)
	}

	var sawMedia bool
	deadline := time.After(2 * time.Second)
	for !sawMedia {
		select {
		case b := <-gotBatchCh:
			if b.Media {
				sawMedia = true
			}
		case <-deadline:
			t.Fatal("timed out waiting for Media=true sync after creating subdir")
		}
	}

	// Removing a doc triggers Docs=true.
	docFile := filepath.Join(docsDir, "guide.md")
	if err := os.WriteFile(docFile, []byte("# Guide"), 0o644); err != nil {
		t.Fatal(err)
	}
	select {
	case b := <-gotBatchCh:
		if !b.Docs {
			t.Fatalf("expected Docs=true on doc create, got %+v", b)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for Docs=true create")
	}
	if err := os.Remove(docFile); err != nil {
		t.Fatal(err)
	}
	select {
	case b := <-gotBatchCh:
		if !b.Docs {
			t.Fatalf("expected Docs=true on doc delete, got %+v", b)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for Docs=true delete")
	}

	cancel()
	if err := <-done; err != nil {
		t.Fatalf("Run returned error: %v", err)
	}

	mu.Lock()
	count := len(batches)
	mu.Unlock()
	if count == 0 {
		t.Fatal("expected at least one recorded batch")
	}
}

func TestVaultWatcherDetectsMissingRootCreation(t *testing.T) {
	tmpDir := t.TempDir()
	missingDocsDir := filepath.Join(tmpDir, "vault", "Docs")

	gotBatchCh := make(chan VaultChangeSet, 10)
	w, err := NewVaultWatcher(VaultWatcherConfig{
		DocsDir:          missingDocsDir,
		Debounce:         50 * time.Millisecond,
		FallbackInterval: -1,
		OnSync: func(_ context.Context, changes VaultChangeSet) {
			gotBatchCh <- changes
		},
	})
	if err != nil {
		t.Fatalf("NewVaultWatcher: %v", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() {
		done <- w.Run(ctx)
	}()

	// Create parent dir, wait briefly so ancestor watch registers it, then create target dir and file.
	if err := os.MkdirAll(filepath.Dir(missingDocsDir), 0o755); err != nil {
		t.Fatal(err)
	}
	time.Sleep(40 * time.Millisecond)
	if err := os.MkdirAll(missingDocsDir, 0o755); err != nil {
		t.Fatal(err)
	}
	time.Sleep(40 * time.Millisecond)
	if err := os.WriteFile(filepath.Join(missingDocsDir, "intro.md"), []byte("# Intro"), 0o644); err != nil {
		t.Fatal(err)
	}

	var sawDocs bool
	deadline := time.After(2 * time.Second)
	for !sawDocs {
		select {
		case b := <-gotBatchCh:
			if b.Docs {
				sawDocs = true
			}
		case <-deadline:
			t.Fatal("timed out waiting for Docs=true after creating missing root")
		}
	}

	cancel()
	if err := <-done; err != nil {
		t.Fatalf("Run returned error: %v", err)
	}
}

func TestVaultWatcherAttachmentsAndTopLevelVaultRoot(t *testing.T) {
	tmpDir := t.TempDir()
	vaultDir := filepath.Join(tmpDir, "vault")
	attDir := filepath.Join(vaultDir, "Attachments")
	nestedDir := filepath.Join(vaultDir, "RandomSub")
	obsidianDir := filepath.Join(vaultDir, ".obsidian")
	for _, dir := range []string{vaultDir, attDir, nestedDir, obsidianDir} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}

	gotBatchCh := make(chan VaultChangeSet, 10)
	w, err := NewVaultWatcher(VaultWatcherConfig{
		AttachmentsDir:   attDir,
		VaultRootDir:     vaultDir,
		Debounce:         50 * time.Millisecond,
		FallbackInterval: -1,
		OnSync: func(_ context.Context, changes VaultChangeSet) {
			gotBatchCh <- changes
		},
	})
	if err != nil {
		t.Fatalf("NewVaultWatcher: %v", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() {
		done <- w.Run(ctx)
	}()

	// Non-attachment files in unrelated nested dir and dotdirs must be ignored.
	if err := os.WriteFile(filepath.Join(nestedDir, "ignored.png"), []byte("png"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(obsidianDir, "ignored.md"), []byte("# Hidden"), 0o644); err != nil {
		t.Fatal(err)
	}
	select {
	case b := <-gotBatchCh:
		t.Fatalf("expected unrelated nested non-md files and .obsidian files to be ignored, got %+v", b)
	case <-time.After(160 * time.Millisecond):
	}

	// Markdown files under vault root and nested subdirectories trigger VaultFiles=true only.
	if err := os.WriteFile(filepath.Join(vaultDir, "scratch.md"), []byte("# Scratch"), 0o644); err != nil {
		t.Fatal(err)
	}
	select {
	case b := <-gotBatchCh:
		if !b.VaultFiles || b.Attachments || b.Drafts || b.Docs || b.Media {
			t.Fatalf("expected only VaultFiles=true for root .md, got %+v", b)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for root VaultFiles=true")
	}
	if err := os.WriteFile(filepath.Join(nestedDir, "deep.md"), []byte("# Deep"), 0o644); err != nil {
		t.Fatal(err)
	}
	select {
	case b := <-gotBatchCh:
		if !b.VaultFiles || b.Attachments || b.Drafts || b.Docs || b.Media {
			t.Fatalf("expected only VaultFiles=true for nested .md, got %+v", b)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for nested VaultFiles=true")
	}

	// Top-level attachment in vaultRootDir triggers Attachments=true.
	if err := os.WriteFile(filepath.Join(vaultDir, "root-shot.png"), []byte("png"), 0o644); err != nil {
		t.Fatal(err)
	}
	select {
	case b := <-gotBatchCh:
		if !b.Attachments || b.Drafts || b.Docs || b.Media {
			t.Fatalf("expected only Attachments=true for top-level attachment, got %+v", b)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for top-level Attachments=true")
	}

	// Attachment inside recursive AttachmentsDir triggers Attachments=true for .pdf.
	if err := os.WriteFile(filepath.Join(attDir, "spec.pdf"), []byte("%PDF-1.4"), 0o644); err != nil {
		t.Fatal(err)
	}
	select {
	case b := <-gotBatchCh:
		if !b.Attachments {
			t.Fatalf("expected Attachments=true for PDF in AttachmentsDir, got %+v", b)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for AttachmentsDir PDF event")
	}

	cancel()
	if err := <-done; err != nil {
		t.Fatalf("Run returned error: %v", err)
	}
}

func TestVaultWatcherEmitsInboxPaths(t *testing.T) {
	tmpDir := t.TempDir()
	vaultDir := filepath.Join(tmpDir, "vault")
	inboxDir := filepath.Join(vaultDir, "Inbox")
	if err := os.MkdirAll(inboxDir, 0o755); err != nil {
		t.Fatal(err)
	}

	gotBatchCh := make(chan VaultChangeSet, 10)
	w, err := NewVaultWatcher(VaultWatcherConfig{
		InboxDir:         inboxDir,
		VaultRootDir:     vaultDir,
		Debounce:         40 * time.Millisecond,
		FallbackInterval: -1,
		OnSync: func(_ context.Context, changes VaultChangeSet) {
			gotBatchCh <- changes
		},
	})
	if err != nil {
		t.Fatalf("NewVaultWatcher: %v", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() {
		done <- w.Run(ctx)
	}()

	// Sync-conflict file must be ignored for InboxPaths.
	if err := os.WriteFile(filepath.Join(inboxDir, "note.sync-conflict-20261214.md"), []byte("conflict"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(inboxDir, "voice-memo.m4a"), []byte("fakeaudio"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(inboxDir, "quick.md"), []byte("buy oat milk"), 0o644); err != nil {
		t.Fatal(err)
	}

	var seenAudio, seenNote bool
	deadline := time.After(2 * time.Second)
	for !seenAudio || !seenNote {
		select {
		case b := <-gotBatchCh:
			for _, p := range b.InboxPaths {
				if p == "Inbox/voice-memo.m4a" {
					seenAudio = true
				}
				if p == "Inbox/quick.md" {
					seenNote = true
				}
				if filepath.Base(p) == "note.sync-conflict-20261214.md" {
					t.Fatalf("unexpected sync-conflict in InboxPaths: %+v", b.InboxPaths)
				}
			}
		case <-deadline:
			t.Fatalf("timed out waiting for InboxPaths (seenAudio=%v seenNote=%v)", seenAudio, seenNote)
		}
	}

	cancel()
	if err := <-done; err != nil {
		t.Fatalf("Run returned error: %v", err)
	}
}
