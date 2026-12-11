import {
  Bookmark,
  ExternalLink,
  Eye,
  Heart,
  ImagePlus,
  MessageCircle,
  Plus,
  Quote,
  RefreshCw,
  Repeat2,
  Save,
  Send,
  Trash2,
  Upload,
} from "lucide-react";
import { useEffect, useMemo, useRef, useState } from "react";

import {
  artifactFileUrl,
  createPost,
  deletePost,
  deriveImageTitle,
  IMAGE_FILE_ACCEPT,
  resolvePostBadge,
  syncObsidianVault,
  syncSocialMedia,
  updatePost,
  uploadArtifact,
} from "../api/client.js";
import type { Artifact, CuratedEvent, PostDocument } from "../api/schema.js";
import {
  buildPostSourceFilterOptions,
  filterPostsBySource,
  formatPostListDate,
  formatSourceFilterLabel,
  sortPostsReverseChronological,
} from "../lib/posts.js";
import { safeHttpUrl } from "../lib/safeUrl.js";
import { AlertBanner } from "./ui.js";

export interface BlogEditorViewProps {
  readonly posts: readonly PostDocument[];
  readonly artifacts: readonly Artifact[];
  readonly curatedEvents?: readonly CuratedEvent[] | undefined;
  readonly selectedId: string | null;
  readonly onSelectId: (id: string | null) => void;
  readonly onRefresh: () => Promise<void>;
  readonly onToast?: ((message: string) => void) | undefined;
}

const BADGE_CLASSES = {
  green: "badge badge-ok",
  amber: "badge badge-warn",
  slate: "badge badge-info",
  zinc: "badge badge-neutral",
} as const;

function buildPostSnapshot(input: {
  readonly id: string | null;
  readonly title: string;
  readonly summary: string;
  readonly tagsText: string;
  readonly bodyMdx: string;
  readonly giscusEnabled: boolean;
}): string {
  return JSON.stringify(input);
}

function snapshotFromPost(post: PostDocument | null): string {
  if (post === null) {
    return buildPostSnapshot({
      id: null,
      title: "",
      summary: "",
      tagsText: "",
      bodyMdx: "",
      giscusEnabled: true,
    });
  }

  return buildPostSnapshot({
    id: post.frontmatter.id,
    title: post.frontmatter.title,
    summary: post.frontmatter.summary ?? "",
    tagsText: post.frontmatter.tags.join(", "),
    bodyMdx: post.bodyMdx,
    giscusEnabled: post.frontmatter.giscusEnabled,
  });
}

export function BlogEditorView(props: BlogEditorViewProps) {
  const imageInputRef = useRef<HTMLInputElement | null>(null);
  const [sourceFilter, setSourceFilter] = useState<string>("all");
  const [saving, setSaving] = useState(false);
  const [syncingVault, setSyncingVault] = useState(false);
  const [syncingSocial, setSyncingSocial] = useState(false);
  const [imagePickerOpen, setImagePickerOpen] = useState(false);
  const [uploadingImage, setUploadingImage] = useState(false);
  const [imageError, setImageError] = useState("");
  const [confirmDeleteId, setConfirmDeleteId] = useState<string | null>(null);
  const [deletingId, setDeletingId] = useState<string | null>(null);
  const [postError, setPostError] = useState("");
  const [remoteUpdateAvailable, setRemoteUpdateAvailable] = useState(false);

  const sortedPosts = useMemo(() => sortPostsReverseChronological(props.posts), [props.posts]);

  const sourceOptions = useMemo(
    () => buildPostSourceFilterOptions(sortedPosts, props.curatedEvents),
    [sortedPosts, props.curatedEvents],
  );

  const filteredPosts = useMemo(
    () => filterPostsBySource(sortedPosts, sourceFilter, props.curatedEvents),
    [sortedPosts, sourceFilter, props.curatedEvents],
  );

  const [syncedPostId, setSyncedPostId] = useState<string | null>(
    () => filteredPosts[0]?.frontmatter.id ?? null,
  );

  const resolvedSelectedId = props.selectedId ?? syncedPostId;

  const selectedPost =
    filteredPosts.find((p) => p.frontmatter.id === resolvedSelectedId) ?? filteredPosts[0] ?? null;

  const [baselineSnapshot, setBaselineSnapshot] = useState<string>(() =>
    snapshotFromPost(selectedPost),
  );

  const [title, setTitle] = useState(selectedPost?.frontmatter.title ?? "");
  const [summary, setSummary] = useState(selectedPost?.frontmatter.summary ?? "");
  const [tagsText, setTagsText] = useState(selectedPost?.frontmatter.tags.join(", ") ?? "");
  const [bodyMdx, setBodyMdx] = useState(selectedPost?.bodyMdx ?? "");

  const [giscusEnabled, setGiscusEnabled] = useState(
    selectedPost?.frontmatter.giscusEnabled ?? true,
  );

  const currentSnapshot = buildPostSnapshot({
    id: syncedPostId,
    title,
    summary,
    tagsText,
    bodyMdx,
    giscusEnabled,
  });

  const isDirty = syncedPostId !== null && currentSnapshot !== baselineSnapshot;

  useEffect(() => {
    const nextId = selectedPost?.frontmatter.id ?? null;
    const nextSnapshot = snapshotFromPost(selectedPost);

    if (nextId === syncedPostId && nextSnapshot === baselineSnapshot) {
      return;
    }

    if (nextId === syncedPostId && isDirty) {
      setRemoteUpdateAvailable(true);

      return;
    }

    if (nextId !== syncedPostId && isDirty && syncedPostId !== null) {
      const syncedStillExists = filteredPosts.some((p) => p.frontmatter.id === syncedPostId);

      if (syncedStillExists && props.selectedId === null) {
        return;
      }
    }

    setSyncedPostId(nextId);
    setBaselineSnapshot(nextSnapshot);
    setTitle(selectedPost?.frontmatter.title ?? "");
    setSummary(selectedPost?.frontmatter.summary ?? "");
    setTagsText(selectedPost?.frontmatter.tags.join(", ") ?? "");
    setBodyMdx(selectedPost?.bodyMdx ?? "");
    setGiscusEnabled(selectedPost?.frontmatter.giscusEnabled ?? true);
    setConfirmDeleteId(null);
    setRemoteUpdateAvailable(false);
    setPostError("");
  }, [selectedPost, syncedPostId, baselineSnapshot, isDirty, filteredPosts, props.selectedId]);

  function selectPost(post: PostDocument) {
    setSyncedPostId(post.frontmatter.id);
    setBaselineSnapshot(snapshotFromPost(post));
    props.onSelectId(post.frontmatter.id);
    setTitle(post.frontmatter.title);
    setSummary(post.frontmatter.summary ?? "");
    setTagsText(post.frontmatter.tags.join(", "));
    setBodyMdx(post.bodyMdx);
    setGiscusEnabled(post.frontmatter.giscusEnabled);
    setConfirmDeleteId(null);
    setRemoteUpdateAvailable(false);
    setPostError("");
  }

  async function handleCreateDraft() {
    if (saving) {
      return;
    }

    setSaving(true);
    setPostError("");

    try {
      const created = await createPost({
        title: `New Draft ${new Date().toISOString().slice(0, 10)}`,
        kind: "article",
        bodyMdx: "## Idea\n\nStart writing here...",
        tags: [],
      });

      await props.onRefresh();
      selectPost(created);
    } catch (error) {
      setPostError(error instanceof Error ? error.message : String(error));
    } finally {
      setSaving(false);
    }
  }

  async function handleSave(publishToggle?: boolean) {
    if (selectedPost === null || saving) {
      return;
    }

    setSaving(true);
    setPostError("");

    try {
      const tags: string[] = [];

      for (const raw of tagsText.split(",")) {
        const t = raw.trim();

        if (t.length > 0) {
          tags.push(t);
        }
      }

      const nextPublish = publishToggle ?? selectedPost.frontmatter.publish;

      const nextStatus =
        publishToggle !== undefined
          ? publishToggle
            ? "published"
            : "draft"
          : selectedPost.frontmatter.status === "archived"
            ? "archived"
            : nextPublish
              ? "published"
              : "draft";

      const updated = await updatePost(selectedPost.frontmatter.id, {
        title,
        summary,
        tags,
        bodyMdx,
        giscusEnabled,
        publish: nextPublish,
        status: nextStatus,
      });

      await props.onRefresh();
      selectPost(updated);
    } catch (error) {
      setPostError(error instanceof Error ? error.message : String(error));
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

      for (const candidate of filteredPosts) {
        if (candidate.frontmatter.id !== post.frontmatter.id) {
          nextPost = candidate;
          break;
        }
      }

      if (selectedPost?.frontmatter.id === post.frontmatter.id) {
        if (nextPost !== null) {
          selectPost(nextPost);
        } else {
          setSyncedPostId(null);
          setBaselineSnapshot(snapshotFromPost(null));
          props.onSelectId(null);
          setTitle("");
          setSummary("");
          setTagsText("");
          setBodyMdx("");
          setGiscusEnabled(true);
          setRemoteUpdateAvailable(false);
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
    if (syncingVault) {
      return;
    }

    setSyncingVault(true);
    setPostError("");

    try {
      const res = await syncObsidianVault();
      await props.onRefresh();
      props.onToast?.(
        `Vault synced (${String(res.drafts.synced)} drafts updated, ${String(res.drafts.deleted)} drafts pruned, ${String(res.media.synced)} media items).`,
      );
    } catch (error) {
      setPostError(error instanceof Error ? error.message : String(error));
    } finally {
      setSyncingVault(false);
    }
  }

  async function handleSyncSocial() {
    setSyncingSocial(true);
    setPostError("");

    try {
      const res = await syncSocialMedia();
      await props.onRefresh();
      props.onToast?.(
        `Social sync complete (${String(res.metaUpdated ?? 0)} metadata updated, ${String(res.enriched)} media enriched, ${String(res.postsRepaired ?? 0)} timestamps repaired).`,
      );
    } catch (error) {
      setPostError(error instanceof Error ? error.message : String(error));
    } finally {
      setSyncingSocial(false);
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

  return (
    <div className="grid grid-cols-1 gap-4 lg:grid-cols-12">
      <section className="ui-card min-w-0 space-y-3 overflow-hidden p-3 lg:col-span-4">
        <div className="flex items-center justify-between gap-2">
          <h2 className="text-sm font-bold text-foreground">Posts &amp; Thoughts</h2>
          <div className="flex items-center gap-1.5">
            <button
              type="button"
              disabled={syncingVault}
              onClick={() => void handleSyncVault()}
              className="btn btn-sm"
            >
              <RefreshCw className={`h-3 w-3 ${syncingVault ? "animate-spin" : ""}`} />
              Sync Vault
            </button>
            <button
              type="button"
              disabled={saving || deletingId !== null}
              onClick={() => void handleCreateDraft()}
              className="btn btn-sm btn-primary"
            >
              <Plus className="h-3.5 w-3.5" />
              New Draft
            </button>
          </div>
        </div>

        <select
          aria-label="Filter posts by source"
          value={sourceFilter}
          onChange={(e) => setSourceFilter(e.target.value)}
          className="w-full rounded border border-border bg-popover px-2 py-1.5 text-xs text-popover-foreground"
        >
          {sourceOptions.map((opt) => (
            <option key={opt.value} value={opt.value}>
              {opt.label} ({String(opt.count)})
            </option>
          ))}
        </select>

        <div className="max-h-[34rem] space-y-2 overflow-y-auto overflow-x-hidden">
          {filteredPosts.length === 0 ? (
            <p className="rounded border border-dashed border-border p-4 text-center text-xs text-muted-foreground">
              No posts match this source filter.
            </p>
          ) : (
            filteredPosts.map((post) => {
              const badge = resolvePostBadge(post);
              const active = selectedPost?.frontmatter.id === post.frontmatter.id;
              const postDate = formatPostListDate(post);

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
                    <span className="min-w-0 flex-1 break-words text-sm font-semibold text-foreground [overflow-wrap:anywhere]">
                      {post.frontmatter.title}
                    </span>
                    <span className={`shrink-0 ${BADGE_CLASSES[badge.tone]}`}>{badge.label}</span>
                  </div>
                  <div className="mt-1 flex flex-wrap items-center gap-1.5 text-[11px] text-muted-foreground">
                    <span>{formatSourceFilterLabel(post.frontmatter.source)}</span>
                    <span>·</span>
                    <span>{post.frontmatter.kind}</span>
                    {postDate.length > 0 && (
                      <>
                        <span>·</span>
                        <span>{postDate}</span>
                      </>
                    )}
                    {post.frontmatter.sourceEventId !== undefined &&
                      post.frontmatter.sourceEventId.length > 0 && (
                        <>
                          <span>·</span>
                          <span>event</span>
                        </>
                      )}
                  </div>
                </button>
              );
            })
          )}
        </div>
      </section>

      <section className="ui-card min-w-0 space-y-3 overflow-hidden p-4 lg:col-span-8">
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
                <label className="flex items-center gap-1.5 text-xs text-foreground">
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
                  className="btn btn-sm"
                >
                  <ImagePlus className="h-3.5 w-3.5 text-accent-text" />
                  Insert Image
                </button>
                <button
                  type="button"
                  disabled={saving || deletingId !== null}
                  onClick={() => void handleSave()}
                  className="btn btn-sm"
                >
                  <Save className="h-3.5 w-3.5" />
                  {selectedPost.frontmatter.status === "archived" ? "Save Archived" : "Save Draft"}
                </button>
                <button
                  type="button"
                  disabled={saving || deletingId !== null}
                  onClick={() => void handleSave(!selectedPost.frontmatter.publish)}
                  className="btn btn-sm btn-primary"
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
                      className="btn btn-sm btn-danger"
                    >
                      {deletingId === selectedPost.frontmatter.id
                        ? "Deleting..."
                        : "Confirm Delete"}
                    </button>
                    <button
                      type="button"
                      onClick={() => setConfirmDeleteId(null)}
                      className="btn btn-sm"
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
                    className="btn btn-sm btn-danger"
                  >
                    <Trash2 className="h-3.5 w-3.5" />
                    Delete
                  </button>
                )}
              </div>
            </div>

            {remoteUpdateAvailable && (
              <AlertBanner variant="info">
                <span>
                  This post changed on the server while you had unsaved edits. Reload remote version
                  or keep editing.
                </span>
                <div className="flex items-center gap-2">
                  <button
                    type="button"
                    onClick={() => selectPost(selectedPost)}
                    className="btn btn-sm btn-primary"
                  >
                    Reload Remote
                  </button>
                  <button
                    type="button"
                    onClick={() => setRemoteUpdateAvailable(false)}
                    className="btn btn-sm"
                  >
                    Dismiss
                  </button>
                </div>
              </AlertBanner>
            )}
            {postError.length > 0 && <AlertBanner variant="danger">{postError}</AlertBanner>}

            {(selectedPost.frontmatter.source === "x" ||
              selectedPost.frontmatter.source === "bluesky") && (
              <div className="space-y-2 rounded-lg border border-border bg-popover/70 p-3 text-xs">
                <div className="flex flex-wrap items-center justify-between gap-2">
                  <div className="flex min-w-0 flex-wrap items-center gap-2">
                    <span className="font-bold text-foreground">
                      {formatSourceFilterLabel(selectedPost.frontmatter.source)}
                    </span>
                    {selectedPost.frontmatter.socialMeta?.authorName !== undefined &&
                      selectedPost.frontmatter.socialMeta.authorName.length > 0 && (
                        <span className="font-semibold text-foreground">
                          {selectedPost.frontmatter.socialMeta.authorName}
                        </span>
                      )}
                    {selectedPost.frontmatter.socialMeta?.authorHandle !== undefined &&
                      selectedPost.frontmatter.socialMeta.authorHandle.length > 0 && (
                        <span className="text-muted-foreground">
                          @{selectedPost.frontmatter.socialMeta.authorHandle}
                        </span>
                      )}
                    {selectedPost.frontmatter.socialMeta?.language !== undefined &&
                      selectedPost.frontmatter.socialMeta.language.length > 0 && (
                        <span className="rounded border border-border px-1.5 py-0.5 text-[10px] font-bold uppercase text-muted-foreground">
                          {selectedPost.frontmatter.socialMeta.language}
                        </span>
                      )}
                    {selectedPost.frontmatter.socialMeta?.edited === true && (
                      <span className="rounded border border-border px-1.5 py-0.5 text-[10px] font-semibold text-muted-foreground">
                        Edited
                      </span>
                    )}
                  </div>
                  <div className="flex items-center gap-1.5">
                    {(() => {
                      const safeExternalUrl = safeHttpUrl(selectedPost.frontmatter.externalUrl);

                      return safeExternalUrl !== null ? (
                        <a
                          href={safeExternalUrl}
                          target="_blank"
                          rel="noreferrer"
                          className="btn btn-sm"
                        >
                          <ExternalLink className="h-3 w-3" />
                          Open
                        </a>
                      ) : null;
                    })()}
                    <button
                      type="button"
                      disabled={syncingSocial}
                      onClick={() => void handleSyncSocial()}
                      className="btn btn-sm"
                    >
                      <RefreshCw className={`h-3 w-3 ${syncingSocial ? "animate-spin" : ""}`} />
                      Refresh Social Data
                    </button>
                  </div>
                </div>

                {selectedPost.frontmatter.socialMeta !== undefined ? (
                  <>
                    <div className="flex flex-wrap items-center gap-2 text-[11px]">
                      <span className="badge badge-info inline-flex items-center gap-1">
                        <MessageCircle className="h-3 w-3" />
                        {String(selectedPost.frontmatter.socialMeta.replies ?? 0)} replies
                      </span>
                      <span className="badge badge-ok inline-flex items-center gap-1">
                        <Repeat2 className="h-3 w-3" />
                        {String(selectedPost.frontmatter.socialMeta.reposts ?? 0)} reposts
                      </span>
                      <span className="badge badge-danger inline-flex items-center gap-1">
                        <Heart className="h-3 w-3" />
                        {String(selectedPost.frontmatter.socialMeta.likes ?? 0)} likes
                      </span>
                      {(selectedPost.frontmatter.socialMeta.quotes ?? 0) > 0 && (
                        <span className="badge badge-neutral inline-flex items-center gap-1">
                          <Quote className="h-3 w-3" />
                          {String(selectedPost.frontmatter.socialMeta.quotes)} quotes
                        </span>
                      )}
                      {(selectedPost.frontmatter.socialMeta.bookmarks ?? 0) > 0 && (
                        <span className="badge badge-warn inline-flex items-center gap-1">
                          <Bookmark className="h-3 w-3" />
                          {String(selectedPost.frontmatter.socialMeta.bookmarks)} bookmarks
                        </span>
                      )}
                      {(selectedPost.frontmatter.socialMeta.views ?? 0) > 0 && (
                        <span className="badge badge-neutral inline-flex items-center gap-1">
                          <Eye className="h-3 w-3" />
                          {String(selectedPost.frontmatter.socialMeta.views)} views
                        </span>
                      )}
                    </div>
                    {selectedPost.frontmatter.socialMeta.linkCard !== undefined && (
                      <p className="truncate text-[11px] text-muted-foreground">
                        Link card:{" "}
                        <span className="font-semibold text-foreground">
                          {selectedPost.frontmatter.socialMeta.linkCard.title ??
                            selectedPost.frontmatter.socialMeta.linkCard.url}
                        </span>
                        {selectedPost.frontmatter.socialMeta.linkCard.domain !== undefined &&
                          selectedPost.frontmatter.socialMeta.linkCard.domain.length > 0 &&
                          ` (${selectedPost.frontmatter.socialMeta.linkCard.domain})`}
                      </p>
                    )}
                    {selectedPost.frontmatter.socialMeta.quote !== undefined && (
                      <p className="truncate text-[11px] text-muted-foreground">
                        Quoted{" "}
                        {selectedPost.frontmatter.socialMeta.quote.authorHandle !== undefined &&
                        selectedPost.frontmatter.socialMeta.quote.authorHandle.length > 0
                          ? `@${selectedPost.frontmatter.socialMeta.quote.authorHandle}`
                          : "post"}
                        :{" "}
                        <span className="text-foreground">
                          {selectedPost.frontmatter.socialMeta.quote.text ?? ""}
                        </span>
                      </p>
                    )}
                  </>
                ) : (
                  <p className="text-[11px] text-muted-foreground">
                    Reactions and author metadata not synced yet. Click Refresh Social Data to fetch
                    them.
                  </p>
                )}
              </div>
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
                      accept={IMAGE_FILE_ACCEPT}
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
                        <p className="truncate px-1.5 py-1 text-[10px] text-foreground">
                          {art.title}
                        </p>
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
