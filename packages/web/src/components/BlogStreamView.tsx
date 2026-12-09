import type { PublicPost } from "@big-boi/schema";
import { ExternalLink, Search } from "lucide-react";
import { useState } from "react";

import { ProfileCard } from "./ProfileCard.js";

export interface BlogStreamViewProps {
  readonly posts: readonly PublicPost[];
}

type PostTab = "all" | "articles" | "thoughts";

const IMAGE_URL_REGEX = /!\[[^\]]*\]\(([^)\s]+)\)/;
const INSTAGRAM_CODE_REGEX = /\/(?:p|reel)\/([A-Za-z0-9_-]+)/;

function extractThumbnailUrl(post: PublicPost): string | undefined {
  const match = IMAGE_URL_REGEX.exec(post.bodyMdx);

  return match?.[1];
}

function extractInstagramShortcode(url: string | undefined): string | undefined {
  if (url === undefined) {
    return undefined;
  }

  const match = INSTAGRAM_CODE_REGEX.exec(url);

  return match?.[1];
}

function formatSourceLabel(source: PublicPost["frontmatter"]["source"]): string {
  if (source === "instagram") {
    return "Instagram";
  }

  if (source === "x") {
    return "X / Twitter";
  }

  if (source === "notion") {
    return "Notion";
  }

  if (source === "bluesky") {
    return "Bluesky";
  }

  if (source === "linkedin") {
    return "LinkedIn";
  }

  if (source === "github") {
    return "GitHub";
  }

  if (source === "obsidian") {
    return "Obsidian";
  }

  return "Blog";
}

function renderCardBody(post: PublicPost) {
  const thumbUrl = extractThumbnailUrl(post);

  const igShortcode =
    post.frontmatter.source === "instagram"
      ? extractInstagramShortcode(post.frontmatter.externalUrl)
      : undefined;

  if (igShortcode !== undefined) {
    return (
      <div className="mx-auto max-w-[540px] space-y-4 text-left">
        <div className="overflow-hidden rounded-lg border border-border bg-white shadow-sm">
          <iframe
            src={`https://www.instagram.com/p/${igShortcode}/embed/captioned/`}
            title={post.frontmatter.title}
            loading="lazy"
            className="h-[520px] w-full border-0"
          />
        </div>
        {post.bodyMdx.trim().length > 0 && (
          <p className="whitespace-pre-wrap text-sm leading-relaxed text-input">{post.bodyMdx}</p>
        )}
      </div>
    );
  }

  if (post.frontmatter.source === "x") {
    return (
      <div className="space-y-3 text-left">
        <p className="whitespace-pre-wrap text-base leading-relaxed text-input">
          {post.bodyMdx.trim().length > 0 ? post.bodyMdx : post.frontmatter.summary}
        </p>
      </div>
    );
  }

  return (
    <div className="space-y-3 text-left">
      {thumbUrl !== undefined && (
        <a href={`/blogs/${post.frontmatter.slug}`} className="block overflow-hidden">
          <img
            src={thumbUrl}
            alt={post.frontmatter.title}
            loading="lazy"
            className="max-h-72 w-full rounded-lg border border-border object-cover"
          />
        </a>
      )}

      {post.frontmatter.summary !== undefined &&
      post.frontmatter.summary !== post.frontmatter.title ? (
        <p className="text-base leading-relaxed text-input">{post.frontmatter.summary}</p>
      ) : (
        <p className="line-clamp-4 text-sm leading-relaxed text-input">{post.bodyMdx}</p>
      )}
    </div>
  );
}

export function BlogStreamView(props: BlogStreamViewProps) {
  const [activeTab, setActiveTab] = useState<PostTab>("all");
  const [query, setQuery] = useState("");

  const articlesCount = props.posts.filter((p) => p.frontmatter.kind === "article").length;
  const thoughtsCount = props.posts.filter((p) => p.frontmatter.kind === "thought").length;
  const q = query.trim().toLowerCase();

  const filteredPosts = props.posts.filter((post) => {
    if (activeTab === "articles" && post.frontmatter.kind !== "article") {
      return false;
    }

    if (activeTab === "thoughts" && post.frontmatter.kind !== "thought") {
      return false;
    }

    if (q.length === 0) {
      return true;
    }

    const haystack =
      `${post.frontmatter.title} ${post.frontmatter.summary ?? ""} ${post.frontmatter.tags.join(" ")} ${post.frontmatter.source} ${post.bodyMdx}`.toLowerCase();

    return haystack.includes(q);
  });

  const tabs: ReadonlyArray<{ readonly id: PostTab; readonly label: string }> = [
    { id: "all", label: `All (${String(props.posts.length)})` },
    { id: "articles", label: `Articles (${String(articlesCount)})` },
    { id: "thoughts", label: `Thoughts & Social (${String(thoughtsCount)})` },
  ];

  return (
    <div className="mx-auto max-w-3xl space-y-10">
      <div className="rounded-lg border border-border bg-muted p-4 shadow-md">
        <div className="flex flex-wrap items-center justify-between gap-4 border-b border-border pb-3">
          <div className="flex flex-wrap gap-6">
            {tabs.map((tab) => {
              const isSelected = activeTab === tab.id;

              return (
                <button
                  key={tab.id}
                  type="button"
                  onClick={() => setActiveTab(tab.id)}
                  className={`cursor-pointer pb-2 text-sm font-bold transition-colors ${
                    isSelected
                      ? "border-b-2 border-primary text-primary"
                      : "text-muted-foreground hover:text-primary"
                  }`}
                >
                  {tab.label}
                </button>
              );
            })}
          </div>

          <div className="relative min-w-[220px] flex-1 sm:max-w-xs">
            <Search className="absolute top-2.5 left-3 h-4 w-4 text-muted-foreground" />
            <input
              type="search"
              value={query}
              onChange={(e) => setQuery(e.target.value)}
              placeholder="Search articles & thoughts..."
              className="w-full rounded-lg border border-border bg-popover py-1.5 pr-3 pl-9 text-sm text-popover-foreground placeholder:text-muted-foreground"
            />
          </div>
        </div>
      </div>

      <div className="space-y-12 pt-2">
        {filteredPosts.map((post) => (
          <ProfileCard
            key={post.frontmatter.id}
            header={
              <a
                href={`/blogs/${post.frontmatter.slug}`}
                className="text-xl font-bold text-input hover:text-primary"
              >
                {post.frontmatter.title}
              </a>
            }
            footer={
              <div className="flex flex-wrap items-center justify-between gap-3 border-t border-border/40 pt-3 text-xs">
                <div className="flex flex-wrap items-center gap-1.5">
                  <span className="rounded-full bg-secondary px-2.5 py-0.5 font-bold text-secondary-foreground">
                    {formatSourceLabel(post.frontmatter.source)}
                  </span>
                  {post.frontmatter.tags.map((tag) => (
                    <span
                      key={tag}
                      className="rounded-full bg-secondary/80 px-2.5 py-0.5 text-secondary-foreground"
                    >
                      #{tag}
                    </span>
                  ))}
                </div>

                <div className="flex items-center gap-3">
                  <span className="italic text-muted-foreground">
                    Updated: {post.frontmatter.publishedAt.slice(0, 10)} ·{" "}
                    {String(post.readingTimeMinutes)} min read
                  </span>
                  {post.frontmatter.externalUrl !== undefined && (
                    <a
                      href={post.frontmatter.externalUrl}
                      target="_blank"
                      rel="noreferrer"
                      className="inline-flex items-center gap-1 font-semibold text-muted-foreground underline hover:text-primary"
                    >
                      Original
                      <ExternalLink className="h-3 w-3" />
                    </a>
                  )}
                  <a
                    href={`/blogs/${post.frontmatter.slug}`}
                    className="font-bold text-primary underline hover:opacity-80"
                  >
                    Open →
                  </a>
                </div>
              </div>
            }
          >
            {renderCardBody(post)}
          </ProfileCard>
        ))}
      </div>
    </div>
  );
}
