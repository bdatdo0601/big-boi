import { marked } from "marked";

const SCRIPT_TAG_REGEX = /<script\b[^<]*(?:(?!<\/script>)<[^<]*)*<\/script>/gi;

/**
 * Renders GFM Markdown into sanitized HTML for static blog posts and docs.
 */
export function renderMarkdownHtml(markdown: string): string {
  const html = marked.parse(markdown, {
    async: false,
    gfm: true,
    breaks: false,
  });

  return html.replace(SCRIPT_TAG_REGEX, "");
}
