import type { PostDocument } from "@big-boi/schema";
import { Plus, Save, Send } from "lucide-react";
import { useState } from "react";

import { createPost, resolvePostBadge, updatePost } from "../api/client.js";

export interface BlogEditorViewProps {
  readonly posts: readonly PostDocument[];
  readonly onRefresh: () => Promise<void>;
}

const BADGE_CLASSES = {
  green: "bg-emerald-950 text-emerald-300 border-emerald-700",
  amber: "bg-amber-950 text-amber-300 border-amber-700",
  slate: "bg-slate-800 text-slate-300 border-slate-700",
  zinc: "bg-zinc-900 text-zinc-400 border-zinc-700",
} as const;

export function BlogEditorView(props: BlogEditorViewProps) {
  const [selectedId, setSelectedId] = useState<string | null>(
    props.posts[0]?.frontmatter.id ?? null,
  );

  const [sourceFilter, setSourceFilter] = useState<string>("all");
  const [saving, setSaving] = useState(false);

  const selectedPost =
    props.posts.find((p) => p.frontmatter.id === selectedId) ?? props.posts[0] ?? null;

  const [title, setTitle] = useState(selectedPost?.frontmatter.title ?? "");
  const [summary, setSummary] = useState(selectedPost?.frontmatter.summary ?? "");
  const [tagsText, setTagsText] = useState(selectedPost?.frontmatter.tags.join(", ") ?? "");
  const [bodyMdx, setBodyMdx] = useState(selectedPost?.bodyMdx ?? "");

  const [giscusEnabled, setGiscusEnabled] = useState(
    selectedPost?.frontmatter.giscusEnabled ?? true,
  );

  function selectPost(post: PostDocument) {
    setSelectedId(post.frontmatter.id);
    setTitle(post.frontmatter.title);
    setSummary(post.frontmatter.summary ?? "");
    setTagsText(post.frontmatter.tags.join(", "));
    setBodyMdx(post.bodyMdx);
    setGiscusEnabled(post.frontmatter.giscusEnabled);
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
      const tags = tagsText
        .split(",")
        .map((t) => t.trim())
        .filter((t) => t.length > 0);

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

  const filteredPosts =
    sourceFilter === "all"
      ? props.posts
      : props.posts.filter((p) => p.frontmatter.source === sourceFilter);

  return (
    <div className="grid grid-cols-1 gap-4 lg:grid-cols-12">
      <section className="min-w-0 space-y-3 overflow-hidden rounded-lg border border-slate-800 bg-slate-900/50 p-3 lg:col-span-4">
        <div className="flex items-center justify-between">
          <h2 className="text-sm font-semibold text-slate-200">Posts &amp; Thoughts</h2>
          <button
            type="button"
            disabled={saving}
            onClick={() => void handleCreateDraft()}
            className="inline-flex items-center gap-1 rounded bg-emerald-600 px-2.5 py-1 text-xs font-medium text-white hover:bg-emerald-500 disabled:opacity-50"
          >
            <Plus className="h-3.5 w-3.5" />
            New Draft
          </button>
        </div>

        <select
          value={sourceFilter}
          onChange={(e) => setSourceFilter(e.target.value)}
          className="w-full rounded border border-slate-700 bg-slate-950 px-2 py-1.5 text-xs text-slate-200"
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
                    ? "border-emerald-500 bg-slate-800/80"
                    : "border-slate-800 bg-slate-950/60 hover:border-slate-700"
                }`}
              >
                <div className="flex min-w-0 items-start justify-between gap-2">
                  <span className="min-w-0 flex-1 break-words text-sm font-medium text-slate-100 [overflow-wrap:anywhere]">
                    {post.frontmatter.title}
                  </span>
                  <span
                    className={`shrink-0 rounded border px-1.5 py-0.5 text-[10px] font-medium ${BADGE_CLASSES[badge.tone]}`}
                  >
                    {badge.label}
                  </span>
                </div>
                <div className="mt-1 flex items-center gap-2 text-[11px] text-slate-400">
                  <span>{post.frontmatter.source}</span>
                  <span>·</span>
                  <span>{post.frontmatter.kind}</span>
                </div>
              </button>
            );
          })}
        </div>
      </section>

      <section className="min-w-0 space-y-3 overflow-hidden rounded-lg border border-slate-800 bg-slate-900/50 p-4 lg:col-span-8">
        {selectedPost === null ? (
          <p className="text-sm text-slate-400">Select or create a draft to start editing.</p>
        ) : (
          <>
            <div className="flex flex-wrap items-center justify-between gap-2 border-b border-slate-800 pb-3">
              <div className="min-w-0 flex-1">
                <p
                  title={selectedPost.sourceFilePath ?? "Studio only"}
                  className="truncate text-xs text-slate-400"
                >
                  Synced file: {selectedPost.sourceFilePath ?? "Studio only"}
                </p>
              </div>
              <div className="flex items-center gap-2">
                <label className="flex items-center gap-1.5 text-xs text-slate-300">
                  <input
                    type="checkbox"
                    checked={giscusEnabled}
                    onChange={(e) => setGiscusEnabled(e.target.checked)}
                  />
                  Giscus comments
                </label>
                <button
                  type="button"
                  disabled={saving}
                  onClick={() => void handleSave()}
                  className="inline-flex items-center gap-1 rounded border border-slate-700 bg-slate-800 px-3 py-1.5 text-xs font-medium text-slate-100 hover:bg-slate-700"
                >
                  <Save className="h-3.5 w-3.5" />
                  Save to Vault
                </button>
                <button
                  type="button"
                  disabled={saving}
                  onClick={() => void handleSave(!selectedPost.frontmatter.publish)}
                  className="inline-flex items-center gap-1 rounded bg-emerald-600 px-3 py-1.5 text-xs font-medium text-white hover:bg-emerald-500"
                >
                  <Send className="h-3.5 w-3.5" />
                  {selectedPost.frontmatter.publish ? "Unpublish" : "Mark Publishable"}
                </button>
              </div>
            </div>

            <div className="grid grid-cols-1 gap-2 sm:grid-cols-2">
              <input
                value={title}
                onChange={(e) => setTitle(e.target.value)}
                placeholder="Post title"
                className="rounded border border-slate-700 bg-slate-950 px-3 py-1.5 text-sm text-slate-100"
              />
              <input
                value={tagsText}
                onChange={(e) => setTagsText(e.target.value)}
                placeholder="Comma-separated tags"
                className="rounded border border-slate-700 bg-slate-950 px-3 py-1.5 text-sm text-slate-100"
              />
            </div>

            <input
              value={summary}
              onChange={(e) => setSummary(e.target.value)}
              placeholder="Short summary for RSS & cards"
              className="w-full rounded border border-slate-700 bg-slate-950 px-3 py-1.5 text-sm text-slate-100"
            />

            <textarea
              value={bodyMdx}
              onChange={(e) => setBodyMdx(e.target.value)}
              rows={18}
              className="w-full rounded border border-slate-700 bg-slate-950 p-3 font-mono text-xs leading-relaxed text-slate-100"
            />
          </>
        )}
      </section>
    </div>
  );
}
