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

function loadRouterHandler(): (event: { readonly request: RouterRequest }) => RouterResult {
  const source = fs.readFileSync(ROUTER_PATH, "utf8");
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
): RouterResult {
  const handler = loadRouterHandler();

  const request: RouterRequest =
    querystring !== undefined
      ? { uri, headers: { host: { value: host } }, querystring }
      : { uri, headers: { host: { value: host } } };

  return handler({ request });
}

describe("CloudFront subdomain router", () => {
  it("redirects www.datbdo.com to apex datbdo.com preserving path and query", () => {
    const result = invokeRouter("www.datbdo.com", "/blogs/hello", {
      utm_source: { value: "rss" },
    });

    expect(result).toMatchObject({
      statusCode: 301,
      headers: {
        location: { value: "https://datbdo.com/blogs/hello?utm_source=rss" },
      },
    });
  });

  it("rewrites reference, docs, and blogs subdomains to their unified paths", () => {
    const refRoot = invokeRouter("reference.datbdo.com", "/");
    const refShare = invokeRouter("reference.datbdo.com", "/share-target");
    const docsPage = invokeRouter("docs.datbdo.com", "/architecture");
    const blogsPost = invokeRouter("blogs.datbdo.com", "/big-boi-v2");

    expect("uri" in refRoot && refRoot.uri).toBe("/reference/index.html");
    expect("uri" in refShare && refShare.uri).toBe("/share-target/index.html");
    expect("uri" in docsPage && docsPage.uri).toBe("/docs/architecture/index.html");
    expect("uri" in blogsPost && blogsPost.uri).toBe("/blogs/big-boi-v2/index.html");
  });

  it("passes through shared static assets and API paths untouched", () => {
    const asset = invokeRouter("reference.datbdo.com", "/assets/logo.webp");
    const api = invokeRouter("reference.datbdo.com", "/api/ingest/share");
    const data = invokeRouter("blogs.datbdo.com", "/data/events/latest.json");
    const resumePdf = invokeRouter("datbdo.com", "/resume.pdf");
    const resumePage = invokeRouter("datbdo.com", "/resume");

    expect("uri" in asset && asset.uri).toBe("/assets/logo.webp");
    expect("uri" in api && api.uri).toBe("/api/ingest/share");
    expect("uri" in data && data.uri).toBe("/data/events/latest.json");
    expect("uri" in resumePdf && resumePdf.uri).toBe("/resume.pdf");
    expect("uri" in resumePage && resumePage.uri).toBe("/resume/index.html");
  });
});
