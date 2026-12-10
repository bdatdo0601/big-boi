import { ImagePlus, Plus, RefreshCw, Save, Send, Trash2, Upload } from "lucide-react";
import { useMemo, useRef, useState } from "react";

import {
  artifactFileUrl,
  createPost,
  deletePost,
  deriveImageTitle,
  resolvePostBadge,
  syncObsidianVault,
  updatePost,
  uploadArtifact,
} from "../api/client.js";
import type { Artifact, PostDocument } from "../api/schema.js";

export interface BlogEditorViewProps {
  readonly posts: readonly PostDocument[];
  readonly artifacts: readonly Artifact[];
  readonly selectedId: string | null;
  readonly onSelectId: (id: string | null) => void;
  readonly onRefresh: () => Promise<void>;
  readonly onToast?: ((message: string) => void) | undefined;
}

const BADGE_CLASSES = {
  green: "bg-success/20 text-input border-success",
  amber: "bg-primary/20 text-input border-primary",
  slate: "bg-popover text-popover-foreground border-border",
  zinc: "bg-background text-muted-foreground border-border",
} as const;

export function BlogEditorView(props: BlogEditorViewProps) {
  const imageInputRef = useRef<HTMLInputElement | null>(null);
  const [sourceFilter, setSourceFilter] = useState<string>("all");
  const [saving, setSaving] = useState(false);
  const [syncingVault, setSyncingVault] = useState(false);
  const [imagePickerOpen, setImagePickerOpen] = useState(false);
  const [uploadingImage, setUploadingImage] = useState(false);
  const [imageError, setImageError] = useState("");
  const [confirmDeleteId, setConfirmDeleteId] = useState<string | null>(null);
  const [deletingId, setDeletingId] = useState<string | null>(null);
  const [postError, setPostError] = useState("");

  const selectedPost =
    props.posts.find((p) => p.frontmatter.id === props.selectedId) ?? props.posts[0] ?? null;

  const [title, setTitle] = useState(selectedPost?.frontmatter.title ?? "");
  const [summary, setSummary] = useState(selectedPost?.frontmatter.summary ?? "");
  const [tagsText, setTagsText] = useState(selectedPost?.frontmatter.tags.join(", ") ?? "");
  const [bodyMdx, setBodyMdx] = useState(selectedPost?.bodyMdx ?? "");

  const [giscusEnabled, setGiscusEnabled] = useState(
    selectedPost?.frontmatter.giscusEnabled ?? true,
  );

  function selectPost(post: PostDocument) {
    props.onSelectId(post.frontmatter.id);
    setTitle(post.frontmatter.title);
    setSummary(post.frontmatter.summary ?? "");
    setTagsText(post.frontmatter.tags.join(", "));
    setBodyMdx(post.bodyMdx);
    setGiscusEnabled(post.frontmatter.giscusEnabled);
    setConfirmDeleteId(null);
    setPostError("");
  }

  async function handleCreateDraft() {
    setSaving(true);

    try {
      const created = await createPost({
        title: `New Draft ${new Date().toISOString().slice(0, 10)}`,
        kind: "article",
        bodyMdx: "## Idea\n\nStart writing here...",
        tags: [],
      });

      await props.onRefresh();
      selectPost(created);
    } finally {
      setSaving(false);
    }
  }

  async function handleSave(publishToggle?: boolean) {
    if (selectedPost === null) {
      return;
    }

    setSaving(true);

    try {
      const tags: string[] = [];

      for (const raw of tagsText.split(",")) {
        const t = raw.trim();

        if (t.length > 0) {
          tags.push(t);
        }
      }

      const nextPublish = publishToggle ?? selectedPost.frontmatter.publish;

      const updated = await updatePost(selectedPost.frontmatter.id, {
        title,
        summary,
        tags,
        bodyMdx,
        giscusEnabled,
        publish: nextPublish,
        status: nextPublish ? "published" : "draft",
      });

      await props.onRefresh();
      selectPost(updated);
    } finally {
      setSaving(false);
    }
  }

  async function handleDelete(post: PostDocument): Promise<void> {
    setDeletingId(post.frontmatter.id);
    setPostError("");

    try {
      await deletePost(post.frontmatter.id);
      setConfirmDeleteId(null);

      let nextPost: PostDocument | null = null;

      for (const candidate of props.posts) {
        if (candidate.frontmatter.id !== post.frontmatter.id) {
          nextPost = candidate;
          break;
        }
      }

      if (selectedPost?.frontmatter.id === post.frontmatter.id) {
        if (nextPost !== null) {
          selectPost(nextPost);
        } else {
          props.onSelectId(null);
          setTitle("");
          setSummary("");
          setTagsText("");
          setBodyMdx("");
          setGiscusEnabled(true);
        }
      }

      await props.onRefresh();
      props.onToast?.(`Deleted "${post.frontmatter.title}".`);
    } catch (error) {
      setPostError(error instanceof Error ? error.message : String(error));
    } finally {
      setDeletingId(null);
    }
  }

  async function handleSyncVault() {
    setSyncingVault(true);

    try {
      const res = await syncObsidianVault();
      await props.onRefresh();
      props.onToast?.(
        `Vault synced (${String(res.drafts.synced)} drafts updated, ${String(res.drafts.deleted)} drafts pruned, ${String(res.media.synced)} media items).`,
      );
    } finally {
      setSyncingVault(false);
    }
  }

  function storageLabel(post: PostDocument): string {
    if (
      post.sourceFilePath !== undefined &&
      post.sourceFilePath.length > 0 &&
      !post.frontmatter.publish
    ) {
      const baseName = post.sourceFilePath.split(/[/\\]/).pop() ?? post.sourceFilePath;

      return `Obsidian draft: ${baseName} (graduated to Big Boi on publish)`;
    }

    return "Stored in Big Boi";
  }

  const imageArtifacts = useMemo(() => {
    const out: Artifact[] = [];

    for (const art of props.artifacts) {
      if (art.kind === "image") {
        out.push(art);
      }
    }

    return out;
  }, [props.artifacts]);

  function insertArtifactIntoBody(art: Artifact): void {
    const snippet = `\n![${art.title}](${art.assetKey})\n`;
    setBodyMdx((prev) => `${prev.replace(/\s+$/, "")}${snippet}`);
    setImagePickerOpen(false);
  }

  async function handleUploadAndInsertImage(file: File | null): Promise<void> {
    if (file === null || uploadingImage) {
      return;
    }

    setUploadingImage(true);
    setImageError("");

    try {
      const uploaded = await uploadArtifact({
        title: deriveImageTitle(file.name),
        kind: "image",
        visibility: "public",
        gallery: false,
        file,
      });

      await props.onRefresh();
      insertArtifactIntoBody(uploaded);

      if (imageInputRef.current !== null) {
        imageInputRef.current.value = "";
      }
    } catch (error) {
      setImageError(error instanceof Error ? error.message : String(error));
    } finally {
      setUploadingImage(false);
    }
  }

  const filteredPosts =
    sourceFilter === "all"
      ? props.posts
      : props.posts.filter((p) => p.frontmatter.source === sourceFilter);

  return (
    <div className="grid grid-cols-1 gap-4 lg:grid-cols-12">
      <section className="min-w-0 space-y-3 overflow-hidden rounded-lg border border-border bg-card p-3 shadow-md lg:col-span-4">
        <div className="flex items-center justify-between gap-2">
          <h2 className="text-sm font-bold text-primary">Posts &amp; Thoughts</h2>
          <div className="flex items-center gap-1.5">
            <button
              type="button"
              disabled={syncingVault}
              onClick={() => void handleSyncVault()}
              className="inline-flex shrink-0 items-center gap-1 rounded border border-border bg-popover px-2 py-1 text-xs font-semibold text-popover-foreground hover:border-primary disabled:opacity-50"
            >
              <RefreshCw className={`h-3 w-3 ${syncingVault ? "animate-spin" : ""}`} />
              Sync Vault
            </button>
            <button
              type="button"
              disabled={saving}
              onClick={() => void handleCreateDraft()}
              className="inline-flex shrink-0 items-center gap-1 rounded bg-primary px-2.5 py-1 text-xs font-semibold text-primary-foreground hover:opacity-90 disabled:opacity-50"
            >
              <Plus className="h-3.5 w-3.5" />
              New Draft
            </button>
          </div>
        </div>

        <select
          value={sourceFilter}
          onChange={(e) => setSourceFilter(e.target.value)}
          className="w-full rounded border border-border bg-popover px-2 py-1.5 text-xs text-popover-foreground"
        >
          <option value="all">All sources</option>
          <option value="obsidian">Obsidian</option>
          <option value="studio">Studio</option>
          <option value="bluesky">Bluesky</option>
          <option value="github">GitHub</option>
          <option value="manual">Manual</option>
        </select>

        <div className="max-h-[34rem] space-y-2 overflow-y-auto overflow-x-hidden">
          {filteredPosts.map((post) => {
            const badge = resolvePostBadge(post);
            const active = selectedPost?.frontmatter.id === post.frontmatter.id;

            return (
              <button
                key={post.frontmatter.id}
                type="button"
                onClick={() => selectPost(post)}
                className={`w-full overflow-hidden rounded border p-2.5 text-left transition ${
                  active
                    ? "border-primary bg-popover"
                    : "border-border bg-background/60 hover:border-primary/60"
                }`}
              >
                <div className="flex min-w-0 items-start justify-between gap-2">
                  <span className="min-w-0 flex-1 break-words text-sm font-semibold text-input [overflow-wrap:anywhere]">
                    {post.frontmatter.title}
                  </span>
                  <span
                    className={`shrink-0 rounded border px-1.5 py-0.5 text-[10px] font-semibold ${BADGE_CLASSES[badge.tone]}`}
                  >
                    {badge.label}
                  </span>
                </div>
                <div className="mt-1 flex items-center gap-2 text-[11px] text-muted-foreground">
                  <span>{post.frontmatter.source}</span>
                  <span>·</span>
                  <span>{post.frontmatter.kind}</span>
                </div>
              </button>
            );
          })}
        </div>
      </section>

      <section className="min-w-0 space-y-3 overflow-hidden rounded-lg border border-border bg-card p-4 shadow-md lg:col-span-8">
        {selectedPost === null ? (
          <p className="text-sm text-muted-foreground">
            Select or create a draft to start editing.
          </p>
        ) : (
          <>
            <div className="flex flex-wrap items-center justify-between gap-2 border-b border-border pb-3">
              <div className="min-w-0 flex-1">
                <p
                  title={selectedPost.sourceFilePath ?? "Stored in Big Boi"}
                  className="truncate text-xs text-muted-foreground"
                >
                  {storageLabel(selectedPost)}
                </p>
              </div>
              <div className="flex flex-wrap items-center gap-2">
                <label className="flex items-center gap-1.5 text-xs text-input">
                  <input
                    type="checkbox"
                    checked={giscusEnabled}
                    onChange={(e) => setGiscusEnabled(e.target.checked)}
                  />
                  Giscus comments
                </label>
                <button
                  type="button"
                  onClick={() => setImagePickerOpen((prev) => !prev)}
                  className="inline-flex items-center gap-1 rounded border border-border bg-popover px-3 py-1.5 text-xs font-semibold text-popover-foreground hover:border-primary"
                >
                  <ImagePlus className="h-3.5 w-3.5 text-primary" />
                  Insert Image
                </button>
                <button
                  type="button"
                  disabled={saving}
                  onClick={() => void handleSave()}
                  className="inline-flex items-center gap-1 rounded bg-secondary px-3 py-1.5 text-xs font-semibold text-secondary-foreground hover:opacity-90"
                >
                  <Save className="h-3.5 w-3.5" />
                  Save Draft
                </button>
                <button
                  type="button"
                  disabled={saving}
                  onClick={() => void handleSave(!selectedPost.frontmatter.publish)}
                  className="inline-flex items-center gap-1 rounded bg-primary px-3 py-1.5 text-xs font-semibold text-primary-foreground hover:opacity-90"
                >
                  <Send className="h-3.5 w-3.5" />
                  {selectedPost.frontmatter.publish ? "Unpublish" : "Mark Publishable"}
                </button>
                {confirmDeleteId === selectedPost.frontmatter.id ? (
                  <div className="flex items-center gap-1.5">
                    <button
                      type="button"
                      disabled={deletingId === selectedPost.frontmatter.id}
                      onClick={() => {
                        void handleDelete(selectedPost);
                      }}
                      className="rounded bg-destructive px-2.5 py-1.5 text-xs font-semibold text-destructive-foreground disabled:opacity-50"
                    >
                      {deletingId === selectedPost.frontmatter.id
                        ? "Deleting..."
                        : "Confirm Delete"}
                    </button>
                    <button
                      type="button"
                      onClick={() => setConfirmDeleteId(null)}
                      className="rounded border border-border bg-popover px-2.5 py-1.5 text-xs text-popover-foreground hover:border-primary"
                    >
                      Cancel
                    </button>
                  </div>
                ) : (
                  <button
                    type="button"
                    aria-label={`Delete ${selectedPost.frontmatter.title}`}
                    disabled={saving || deletingId === selectedPost.frontmatter.id}
                    onClick={() => setConfirmDeleteId(selectedPost.frontmatter.id)}
                    className="inline-flex items-center gap-1 rounded border border-destructive/60 bg-popover px-2.5 py-1.5 text-xs font-semibold text-destructive hover:border-destructive disabled:opacity-50"
                  >
                    <Trash2 className="h-3.5 w-3.5" />
                    Delete
                  </button>
                )}
              </div>
            </div>

            {postError.length > 0 && (
              <p className="break-words rounded border border-destructive bg-popover px-3 py-2 text-xs text-destructive [overflow-wrap:anywhere]">
                {postError}
              </p>
            )}

            <div className="grid grid-cols-1 gap-2 sm:grid-cols-2">
              <input
                value={title}
                onChange={(e) => setTitle(e.target.value)}
                placeholder="Post title"
                className="rounded border border-border bg-popover px-3 py-1.5 text-sm text-popover-foreground"
              />
              <input
                value={tagsText}
                onChange={(e) => setTagsText(e.target.value)}
                placeholder="Comma-separated tags"
                className="rounded border border-border bg-popover px-3 py-1.5 text-sm text-popover-foreground"
              />
            </div>

            <input
              value={summary}
              onChange={(e) => setSummary(e.target.value)}
              placeholder="Short summary for RSS & cards"
              className="w-full rounded border border-border bg-popover px-3 py-1.5 text-sm text-popover-foreground"
            />

            {imagePickerOpen && (
              <div className="space-y-2 rounded border border-border bg-popover/70 p-3">
                <div className="flex flex-wrap items-center justify-between gap-2">
                  <span className="text-xs font-semibold text-primary">
                    Insert or Upload Blog Image (`asset://`)
                  </span>
                  <label className="inline-flex cursor-pointer items-center gap-1.5 rounded bg-secondary px-2.5 py-1 text-xs font-semibold text-secondary-foreground hover:opacity-90">
                    <Upload className="h-3.5 w-3.5" />
                    {uploadingImage ? "Uploading..." : "Upload & Insert"}
                    <input
                      ref={imageInputRef}
                      type="file"
                      accept="image/*"
                      disabled={uploadingImage}
                      onChange={(e) => {
                        void handleUploadAndInsertImage(e.target.files?.[0] ?? null);
                      }}
                      className="hidden"
                    />
                  </label>
                </div>

                {imageError.length > 0 && <p className="text-xs text-destructive">{imageError}</p>}

                {imageArtifacts.length === 0 ? (
                  <p className="text-xs text-muted-foreground">
                    No images yet. Upload one using the button above.
                  </p>
                ) : (
                  <div className="grid max-h-48 grid-cols-3 gap-2 overflow-y-auto sm:grid-cols-5">
                    {imageArtifacts.slice(0, 20).map((art) => (
                      <button
                        key={art.id}
                        type="button"
                        onClick={() => insertArtifactIntoBody(art)}
                        className="group overflow-hidden rounded border border-border bg-background text-left hover:border-primary"
                      >
                        <img
                          src={artifactFileUrl(art.id)}
                          alt={art.alt ?? art.title}
                          loading="lazy"
                          className="h-16 w-full object-cover"
                        />
                        <p className="truncate px-1.5 py-1 text-[10px] text-input">{art.title}</p>
                      </button>
                    ))}
                  </div>
                )}
              </div>
            )}

            <textarea
              value={bodyMdx}
              onChange={(e) => setBodyMdx(e.target.value)}
              rows={18}
              className="w-full rounded border border-border bg-popover p-3 font-mono text-xs leading-relaxed text-popover-foreground"
            />
          </>
        )}
      </section>
    </div>
  );
}
