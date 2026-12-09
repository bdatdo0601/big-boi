import { loadDocGraph } from "../../lib/content.js";

export function GET() {
  return new Response(JSON.stringify(loadDocGraph()), {
    headers: { "content-type": "application/json; charset=utf-8" },
  });
}
