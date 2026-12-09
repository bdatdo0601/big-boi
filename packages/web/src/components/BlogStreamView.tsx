import type { PublicPost } from "@big-boi/schema";
import { ExternalLink, Search } from "lucide-react";
import { useState } from "react";

export interface BlogStreamViewProps {
  readonly posts: readonly PublicPost[];
}

type PostTab = "all" | "articles" | "thoughts";

const IMAGE_URL_REGEX = /!\[[^\]]*\]\(([^)\s]+)\)/;

function extractThumbnailUrl(post: PublicPost): string | undefined {
  const match = IMAGE_URL_REGEX.exec(post.bodyMdx);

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
    <div className="space-y-6">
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

      <div className="grid grid-cols-1 gap-4 md:grid-cols-2">
        {filteredPosts.map((post) => {
          const thumbUrl = extractThumbnailUrl(post);

          return (
            <article
              key={post.frontmatter.id}
              className="flex flex-col justify-between rounded-lg border border-border bg-card p-5 shadow-md transition-colors hover:border-primary"
            >
              <div>
                <div className="flex flex-wrap items-center justify-between gap-2 text-xs text-muted-foreground">
                  <span className="rounded bg-popover px-2 py-0.5 font-bold uppercase tracking-wider text-primary">
                    {formatSourceLabel(post.frontmatter.source)}
                  </span>
                  <span>
                    {post.frontmatter.publishedAt.slice(0, 10)} · {String(post.readingTimeMinutes)}{" "}
                    min read
                  </span>
                </div>

                {thumbUrl !== undefined && (
                  <a
                    href={`/blogs/${post.frontmatter.slug}`}
                    className="mt-3 block overflow-hidden"
                  >
                    <img
                      src={thumbUrl}
                      alt={post.frontmatter.title}
                      loading="lazy"
                      className="h-44 w-full rounded-lg border border-border object-cover"
                    />
                  </a>
                )}

                <a href={`/blogs/${post.frontmatter.slug}`} className="mt-3 block">
                  <h2 className="text-xl font-bold text-card-foreground hover:text-primary">
                    {post.frontmatter.title}
                  </h2>
                </a>

                {post.frontmatter.summary !== undefined &&
                  post.frontmatter.summary !== post.frontmatter.title && (
                    <p className="mt-1.5 line-clamp-3 text-sm text-input">
                      {post.frontmatter.summary}
                    </p>
                  )}
              </div>

              <div className="mt-4 flex flex-wrap items-center justify-between gap-2">
                <div className="flex flex-wrap gap-1.5">
                  {post.frontmatter.tags.slice(0, 4).map((tag) => (
                    <span
                      key={tag}
                      className="rounded border border-border bg-popover px-2 py-0.5 text-xs text-popover-foreground"
                    >
                      #{tag}
                    </span>
                  ))}
                </div>

                <div className="flex items-center gap-3 text-xs font-semibold">
                  {post.frontmatter.externalUrl !== undefined && (
                    <a
                      href={post.frontmatter.externalUrl}
                      target="_blank"
                      rel="noreferrer"
                      className="inline-flex items-center gap-1 text-muted-foreground underline hover:text-primary"
                    >
                      Source
                      <ExternalLink className="h-3 w-3" />
                    </a>
                  )}
                  <a
                    href={`/blogs/${post.frontmatter.slug}`}
                    className="text-primary underline hover:opacity-80"
                  >
                    Read →
                  </a>
                </div>
              </div>
            </article>
          );
        })}
      </div>
    </div>
  );
}
