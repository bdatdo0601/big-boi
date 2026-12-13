import * as fs from "node:fs";
import * as path from "node:path";
import { fileURLToPath } from "node:url";
import * as vm from "node:vm";
import { describe, expect, it } from "vitest";

const CURRENT_DIR = path.dirname(fileURLToPath(import.meta.url));
const ROUTER_PATH = path.join(CURRENT_DIR, "../src/functions/router.js");

interface RouterQueryValue {
  readonly value: string;
}

interface RouterRequest {
  uri: string;
  headers: {
    host?: { readonly value: string };
  };
  querystring?: Record<string, RouterQueryValue>;
}

interface RouterResponse {
  readonly statusCode: number;
  readonly headers: {
    readonly location: { readonly value: string };
  };
}

type RouterResult = RouterRequest | RouterResponse;

function loadRouterHandler(
  rootDomain = "example.com",
): (event: { readonly request: RouterRequest }) => RouterResult {
  const source = fs
    .readFileSync(ROUTER_PATH, "utf8")
    .replaceAll("__BIGBOI_ROOT_DOMAIN__", rootDomain);

  const script = new vm.Script(`${source}\n;handler;`);
  const context = vm.createContext({});

  const compiled: (event: { readonly request: RouterRequest }) => RouterResult =
    script.runInContext(context);

  return compiled;
}

function invokeRouter(
  host: string,
  uri: string,
  querystring?: Record<string, RouterQueryValue>,
  rootDomain = "example.com",
): RouterResult {
  const handler = loadRouterHandler(rootDomain);

  const request: RouterRequest =
    querystring !== undefined
      ? { uri, headers: { host: { value: host } }, querystring }
      : { uri, headers: { host: { value: host } } };

  return handler({ request });
}

describe("CloudFront subdomain router", () => {
  it("redirects www.example.com to apex example.com preserving path and query", () => {
    const result = invokeRouter("www.example.com", "/blogs/hello", {
      utm_source: { value: "rss" },
    });

    expect(result).toMatchObject({
      statusCode: 301,
      headers: {
        location: { value: "https://example.com/blogs/hello?utm_source=rss" },
      },
    });
  });

  it("rewrites reference, docs, and blogs subdomains to their unified paths", () => {
    const refRoot = invokeRouter("reference.example.com", "/");
    const refShare = invokeRouter("reference.example.com", "/share-target");
    const docsPage = invokeRouter("docs.example.com", "/architecture");
    const blogsPost = invokeRouter("blogs.example.com", "/big-boi-v2");

    expect("uri" in refRoot && refRoot.uri).toBe("/reference/index.html");
    expect("uri" in refShare && refShare.uri).toBe("/share-target/index.html");
    expect("uri" in docsPage && docsPage.uri).toBe("/docs/architecture/index.html");
    expect("uri" in blogsPost && blogsPost.uri).toBe("/blogs/big-boi-v2/index.html");
  });

  it("passes through shared static assets and API paths untouched", () => {
    const asset = invokeRouter("reference.example.com", "/assets/logo.webp");
    const image = invokeRouter("blogs.example.com", "/images/poster.png");
    const api = invokeRouter("reference.example.com", "/api/health");
    const data = invokeRouter("blogs.example.com", "/data/events/latest.json");
    const resumePdf = invokeRouter("example.com", "/resume.pdf");
    const resumePage = invokeRouter("example.com", "/resume");

    expect("uri" in asset && asset.uri).toBe("/assets/logo.webp");
    expect("uri" in image && image.uri).toBe("/images/poster.png");
    expect("uri" in api && api.uri).toBe("/api/health");
    expect("uri" in data && data.uri).toBe("/data/events/latest.json");
    expect("uri" in resumePdf && resumePdf.uri).toBe("/resume.pdf");
    expect("uri" in resumePage && resumePage.uri).toBe("/resume/index.html");
  });

  it("supports legacy v1 route aliases and redirects cross-section links to apex", () => {
    const legacyDocs = invokeRouter("example.com", "/documentations");
    const legacyLogs = invokeRouter("example.com", "/change-logs");
    const blogToResume = invokeRouter("blogs.example.com", "/resume");
    const docToBlog = invokeRouter("docs.example.com", "/blogs");

    expect("uri" in legacyDocs && legacyDocs.uri).toBe("/docs/index.html");
    expect("uri" in legacyLogs && legacyLogs.uri).toBe("/changelogs/index.html");
    expect(blogToResume).toMatchObject({
      statusCode: 302,
      headers: {
        location: { value: "https://example.com/resume" },
      },
    });
    expect(docToBlog).toMatchObject({
      statusCode: 302,
      headers: {
        location: { value: "https://example.com/blogs" },
      },
    });
  });

  it("rewrites public interest feed aliases and redirects /interest from subdomains", () => {
    const rssAlias = invokeRouter("example.com", "/interest/rss");
    const jsonAlias = invokeRouter("example.com", "/interest/json/");
    const interestPage = invokeRouter("example.com", "/interest");
    const blogToInterest = invokeRouter("blogs.example.com", "/interest/rss");

    expect("uri" in rssAlias && rssAlias.uri).toBe("/interest/rss.xml");
    expect("uri" in jsonAlias && jsonAlias.uri).toBe("/interest/feed.json");
    expect("uri" in interestPage && interestPage.uri).toBe("/interest/index.html");
    expect(blogToInterest).toMatchObject({
      statusCode: 302,
      headers: {
        location: { value: "https://example.com/interest/rss.xml" },
      },
    });
  });

  it("rewrites dotted content slugs to clean index.html while keeping static files intact", () => {
    const docsVersion = invokeRouter("example.com", "/docs/v2.0");
    const docsSubdomainVersion = invokeRouter("docs.example.com", "/v2.0");
    const blogGoRelease = invokeRouter("blogs.example.com", "/go-1.24");
    const staticWebmanifest = invokeRouter("example.com", "/site.webmanifest");

    expect("uri" in docsVersion && docsVersion.uri).toBe("/docs/v2.0/index.html");
    expect("uri" in docsSubdomainVersion && docsSubdomainVersion.uri).toBe("/docs/v2.0/index.html");
    expect("uri" in blogGoRelease && blogGoRelease.uri).toBe("/blogs/go-1.24/index.html");
    expect("uri" in staticWebmanifest && staticWebmanifest.uri).toBe("/site.webmanifest");
  });

  it("strips :443 and :80 port suffixes from Host header before subdomain routing", () => {
    const wwwWithPort = invokeRouter("WWW.EXAMPLE.COM:443", "/blogs/hello");
    const docsWithPort = invokeRouter("docs.example.com:443", "/v2.0");
    const blogsWithPort = invokeRouter("blogs.example.com:80", "/go-1.24");

    expect(wwwWithPort).toMatchObject({
      statusCode: 301,
      headers: {
        location: { value: "https://example.com/blogs/hello" },
      },
    });
    expect("uri" in docsWithPort && docsWithPort.uri).toBe("/docs/v2.0/index.html");
    expect("uri" in blogsWithPort && blogsWithPort.uri).toBe("/blogs/go-1.24/index.html");
  });

  it("routes /privacy and /terms on apex and redirects subdomains to apex", () => {
    const privacyApex = invokeRouter("example.com", "/privacy");
    const termsApex = invokeRouter("example.com", "/terms");
    const blogsToPrivacy = invokeRouter("blogs.example.com", "/privacy");
    const docsToTerms = invokeRouter("docs.example.com", "/terms");

    expect("uri" in privacyApex && privacyApex.uri).toBe("/privacy/index.html");
    expect("uri" in termsApex && termsApex.uri).toBe("/terms/index.html");
    expect(blogsToPrivacy).toMatchObject({
      statusCode: 302,
      headers: {
        location: { value: "https://example.com/privacy" },
      },
    });
    expect(docsToTerms).toMatchObject({
      statusCode: 302,
      headers: {
        location: { value: "https://example.com/terms" },
      },
    });
  });

  it("serves clean HTML routes on default CloudFront domains when rootDomain is empty", () => {
    const rootRes = invokeRouter("d1234567890.cloudfront.net", "/", undefined, "");
    const blogRes = invokeRouter("d1234567890.cloudfront.net", "/blogs/hello", undefined, "");

    expect("uri" in rootRes && rootRes.uri).toBe("/index.html");
    expect("uri" in blogRes && blogRes.uri).toBe("/blogs/hello/index.html");
  });
});
