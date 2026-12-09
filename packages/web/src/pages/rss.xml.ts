import rss from "@astrojs/rss";
import type { APIContext } from "astro";

import { loadPublicPortfolio, loadPublicPosts } from "../lib/content.js";

export function GET(context: APIContext) {
  const portfolio = loadPublicPortfolio();
  const posts = loadPublicPosts();

  return rss({
    title: `${portfolio.basic.name} — Blogs & Thoughts`,
    description: portfolio.basic.summary,
    site: context.site ?? "https://datbdo.com",
    items: posts.map((post) => ({
      title: post.frontmatter.title,
      pubDate: new Date(post.frontmatter.publishedAt),
      description: post.frontmatter.summary ?? post.bodyMdx.slice(0, 160),
      link: `/blogs/${post.frontmatter.slug}/`,
    })),
  });
}
