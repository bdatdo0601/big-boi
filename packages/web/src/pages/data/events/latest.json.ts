import { loadLatestPublicEvents } from "../../../lib/content.js";

export function GET() {
  return new Response(JSON.stringify(loadLatestPublicEvents()), {
    headers: { "content-type": "application/json; charset=utf-8" },
  });
}
