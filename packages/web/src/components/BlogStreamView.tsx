import type { PublicPost } from "@big-boi/schema";
import { Search } from "lucide-react";
import { useEffect, useState } from "react";

export interface BlogStreamViewProps {
  readonly posts: readonly PublicPost[];
}

type PostTab = "all" | "articles" | "thoughts";

const IMAGE_URL_REGEX = /!\[[^\]]*\]\(([^)\s]+)\)/;
const INSTAGRAM_CODE_REGEX = /\/(?:p|reel)\/([A-Za-z0-9_-]+)/;
const MONTHS = ["Jan", "Feb", "Mar", "Apr", "May", "Jun", "Jul", "Aug", "Sep", "Oct", "Nov", "Dec"];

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

function formatReadableDate(iso: string): string {
  const parsed = new Date(iso);

  if (Number.isNaN(parsed.getTime())) {
    return iso.slice(0, 10);
  }

  const day = parsed.getUTCDate();
  const month = MONTHS[parsed.getUTCMonth()] ?? "Jan";
  const year = parsed.getUTCFullYear();

  return `${String(day)}-${month}-${String(year)}`;
}

function formatSourceLabel(source: PublicPost["frontmatter"]["source"]): string {
  if (source === "instagram") {
    return "Instagram";
  }

  if (source === "x") {
    return "Twitter";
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

function useMasonryColumns(): number {
  const [cols, setCols] = useState(3);

  useEffect(() => {
    const update = (): void => {
      if (window.innerWidth < 900) {
        setCols(1);
      } else if (window.innerWidth < 1200) {
        setCols(2);
      } else {
        setCols(3);
      }
    };

    update();
    window.addEventListener("resize", update);

    return () => {
      window.removeEventListener("resize", update);
    };
  }, []);

  return cols;
}

function distributePosts(posts: readonly PublicPost[], colCount: number): PublicPost[][] {
  const cols: PublicPost[][] = Array.from({ length: colCount }, () => []);

  posts.forEach((post, index) => {
    const bucket = cols[index % colCount];

    if (bucket !== undefined) {
      bucket.push(post);
    }
  });

  return cols;
}

function BlogMasonryCard(props: { readonly post: PublicPost }) {
  const { post } = props;
  const thumbUrl = extractThumbnailUrl(post);

  const igShortcode =
    post.frontmatter.source === "instagram"
      ? extractInstagramShortcode(post.frontmatter.externalUrl)
      : undefined;

  const formattedDate = formatReadableDate(post.frontmatter.publishedAt);
  const internalHref = `/blogs/${post.frontmatter.slug}`;

  if (igShortcode !== undefined) {
    return (
      <article className="min-w-0 overflow-hidden rounded-xl bg-popover p-4 text-left shadow-2xl transition-transform hover:-translate-y-0.5">
        <div className="mb-3 overflow-hidden rounded-lg border border-border bg-white shadow-sm">
          <iframe
            src={`https://www.instagram.com/p/${igShortcode}/embed/captioned/`}
            title={post.frontmatter.title}
            loading="lazy"
            className="h-[500px] w-full border-0"
          />
        </div>

        <a
          href={post.frontmatter.externalUrl ?? internalHref}
          target={post.frontmatter.externalUrl !== undefined ? "_blank" : undefined}
          rel={post.frontmatter.externalUrl !== undefined ? "noreferrer" : undefined}
          className="block space-y-3"
        >
          <time className="block text-sm text-muted-foreground">{formattedDate}</time>
          {post.bodyMdx.trim().length > 0 && (
            <blockquote className="my-2 border-l-4 border-primary pl-3 text-sm italic text-input">
              {post.bodyMdx}
            </blockquote>
          )}
          <h5 className="text-base font-bold text-success">Go to Instagram</h5>
        </a>
      </article>
    );
  }

  if (post.frontmatter.source === "x") {
    return (
      <article className="min-w-0 overflow-hidden rounded-xl bg-popover p-5 text-left shadow-2xl transition-transform hover:-translate-y-0.5">
        <a
          href={post.frontmatter.externalUrl ?? internalHref}
          target={post.frontmatter.externalUrl !== undefined ? "_blank" : undefined}
          rel={post.frontmatter.externalUrl !== undefined ? "noreferrer" : undefined}
          className="block space-y-3"
        >
          <div className="space-y-1.5">
            <h4 className="break-words text-xl font-bold text-muted-foreground [overflow-wrap:anywhere]">
              {post.frontmatter.title}
            </h4>
            <time className="block text-sm text-muted-foreground">{formattedDate}</time>
          </div>
          <blockquote className="my-2 break-words whitespace-pre-wrap border-l-4 border-primary pl-3 text-sm italic text-input [overflow-wrap:anywhere]">
            {post.bodyMdx.trim().length > 0 ? post.bodyMdx : post.frontmatter.summary}
          </blockquote>
          <h5 className="text-base font-bold text-success">Go to Twitter</h5>
        </a>
      </article>
    );
  }

  const targetHref =
    post.frontmatter.source === "notion" && post.frontmatter.externalUrl !== undefined
      ? post.frontmatter.externalUrl
      : internalHref;

  const isExternal = targetHref !== internalHref;

  return (
    <article className="min-w-0 overflow-hidden rounded-xl bg-popover p-5 text-left shadow-2xl transition-transform hover:-translate-y-0.5">
      <a
        href={targetHref}
        target={isExternal ? "_blank" : undefined}
        rel={isExternal ? "noreferrer" : undefined}
        className="block space-y-4"
      >
        <div className="space-y-1.5">
          <h4 className="break-words text-xl font-bold text-muted-foreground [overflow-wrap:anywhere]">
            {post.frontmatter.title}
          </h4>
          <time className="block text-sm text-muted-foreground">{formattedDate}</time>
        </div>

        {thumbUrl !== undefined && (
          <img
            src={thumbUrl}
            alt={post.frontmatter.title}
            loading="lazy"
            className="max-h-60 w-full rounded-lg border border-border object-cover"
          />
        )}

        <blockquote className="my-2 break-words border-l-4 border-primary pl-3 text-sm italic text-input [overflow-wrap:anywhere]">
          {post.frontmatter.summary !== undefined &&
          post.frontmatter.summary !== post.frontmatter.title
            ? post.frontmatter.summary
            : post.bodyMdx.slice(0, 220)}
        </blockquote>

        {post.frontmatter.tags.length > 0 && (
          <div className="flex flex-wrap gap-1.5">
            {post.frontmatter.tags.map((tag) => (
              <span
                key={tag}
                className="rounded-full bg-secondary px-2.5 py-0.5 text-xs font-semibold text-secondary-foreground"
              >
                {tag}
              </span>
            ))}
          </div>
        )}

        <h5 className="text-base font-bold text-success">
          {isExternal ? `Go to ${formatSourceLabel(post.frontmatter.source)}` : "View Post"}
        </h5>
      </a>
    </article>
  );
}

export function BlogStreamView(props: BlogStreamViewProps) {
  const [activeTab, setActiveTab] = useState<PostTab>("all");
  const [query, setQuery] = useState("");
  const colCount = useMasonryColumns();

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

  const masonryCols = distributePosts(filteredPosts, colCount);

  return (
    <div className="space-y-8">
      <div className="rounded-lg bg-muted p-4 shadow-md">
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

      <div className="flex w-full items-start gap-6">
        {masonryCols.map((colPosts, colIdx) => (
          <div key={String(colIdx)} className="flex min-w-0 flex-1 flex-col gap-6">
            {colPosts.map((post) => (
              <BlogMasonryCard key={post.frontmatter.id} post={post} />
            ))}
          </div>
        ))}
      </div>
    </div>
  );
}
