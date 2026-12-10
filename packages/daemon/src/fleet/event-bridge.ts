import * as fs from "node:fs/promises";
import * as os from "node:os";
import * as path from "node:path";
import {
  FleetPluginEventEnvelopeSchema,
  PublicEventSchema,
  type FleetPluginEventEnvelope,
  type PublicEvent,
  type PublicEventType,
} from "@big-boi/schema";
import { z } from "zod";

import type { BigBoiRepository } from "../db/repositories.js";

export interface FleetEventEmitter {
  emit(envelope: FleetPluginEventEnvelope): Promise<void>;
}

export const RawFleetBusEventSchema = z.object({
  id: z.number().int().nonnegative(),
  type: z.string().min(1),
  source: z.string().min(1),
  subject: z.string().optional(),
  title: z.string().min(1),
  summary: z.string().optional(),
  url: z.url().optional(),
  repo: z.string().optional(),
  tags: z.array(z.string()).default([]),
  visibility: z.enum(["private", "public"]).optional(),
  timestamp: z.iso.datetime(),
});

export type RawFleetBusEvent = z.infer<typeof RawFleetBusEventSchema>;

export interface PublicEventAllowlistConfig {
  readonly allowedPublicRepos: readonly string[];
  readonly allowedEventTypes: readonly PublicEventType[];
}

export const DEFAULT_PUBLIC_ALLOWLIST: PublicEventAllowlistConfig = {
  allowedPublicRepos: ["bdatdo0601/big-boi", "bdatdo0601/fleet"],
  allowedEventTypes: [
    "github.pr.merged",
    "github.release.published",
    "blog.published",
    "thought.posted",
    "doc.updated",
    "portfolio.updated",
    "reference.published",
  ],
};

function mapFleetEventTypeToPublic(rawType: string): PublicEventType | null {
  switch (rawType) {
    case "github.pr.merged":
      return "github.pr.merged";
    case "github.release.published":
      return "github.release.published";
    case "bigboi.post.published":
    case "blog.published":
      return "blog.published";
    case "bigboi.thought.posted":
    case "thought.posted":
      return "thought.posted";
    case "bigboi.doc.published":
    case "doc.updated":
      return "doc.updated";
    case "bigboi.portfolio.updated":
    case "portfolio.updated":
      return "portfolio.updated";
    case "bigboi.reference.published":
    case "reference.published":
      return "reference.published";
    default:
      return null;
  }
}

export function sanitizeFleetEventForPublic(
  rawEvent: RawFleetBusEvent,
  allowlist: PublicEventAllowlistConfig = DEFAULT_PUBLIC_ALLOWLIST,
): PublicEvent | null {
  const mappedType = mapFleetEventTypeToPublic(rawEvent.type);

  if (mappedType === null || !allowlist.allowedEventTypes.includes(mappedType)) {
    return null;
  }

  if (rawEvent.type.startsWith("github.")) {
    if (rawEvent.repo === undefined || !allowlist.allowedPublicRepos.includes(rawEvent.repo)) {
      return null;
    }
  } else if (rawEvent.visibility !== "public") {
    return null;
  }

  return PublicEventSchema.parse({
    id: `pub-evt-${String(rawEvent.id)}`,
    type: mappedType,
    source: rawEvent.repo ?? rawEvent.source,
    title: rawEvent.title,
    summary: rawEvent.summary,
    url: rawEvent.url,
    tags: rawEvent.tags,
    timestamp: rawEvent.timestamp,
  });
}

export interface ProjectEventsResult {
  readonly projected: readonly PublicEvent[];
  readonly lastCursor: number;
}

export function projectFleetEventsToPublic(
  events: readonly RawFleetBusEvent[],
  repo: BigBoiRepository,
  allowlist: PublicEventAllowlistConfig = DEFAULT_PUBLIC_ALLOWLIST,
): ProjectEventsResult {
  const projected: PublicEvent[] = [];
  let maxId = Number(repo.getKvState("fleet:events:cursor") ?? "0");

  for (const raw of events) {
    if (raw.id > maxId) {
      maxId = raw.id;
    }

    const publicEvent = sanitizeFleetEventForPublic(raw, allowlist);

    if (publicEvent !== null) {
      repo.savePublicEvent(publicEvent);
      projected.push(publicEvent);
    }
  }

  if (events.length > 0) {
    repo.setKvState("fleet:events:cursor", String(maxId), new Date().toISOString());
  }

  return { projected, lastCursor: maxId };
}

async function resolveFleetAdminToken(explicitToken?: string): Promise<string | undefined> {
  const provided = explicitToken?.trim() ?? process.env["FLEET_ADMIN_TOKEN"]?.trim();

  if (provided !== undefined && provided.length > 0) {
    return provided;
  }

  const tokenFile =
    process.env["FLEET_ADMIN_TOKEN_FILE"]?.trim() ||
    path.join(process.env["HOME"] ?? os.homedir(), ".fleet", "admin.token");

  try {
    const raw = (await fs.readFile(tokenFile, "utf8")).trim();

    return raw.length > 0 ? raw : undefined;
  } catch (error) {
    console.debug(`Fleet admin token not read at ${tokenFile}`, error);

    return undefined;
  }
}

export function createHttpFleetEventEmitter(
  fleetApiUrl: string,
  fetchFn: typeof fetch = fetch,
  adminToken?: string,
): FleetEventEmitter {
  const normalizedUrl = fleetApiUrl.replace(/\/+$/, "");

  return {
    async emit(envelope: FleetPluginEventEnvelope): Promise<void> {
      const validated = FleetPluginEventEnvelopeSchema.parse(envelope);
      const token = await resolveFleetAdminToken(adminToken);

      const headers =
        token !== undefined
          ? {
              "content-type": "application/json",
              "X-Fleet-Admin-Token": token,
            }
          : {
              "content-type": "application/json",
            };

      const response = await fetchFn(`${normalizedUrl}/v1/events`, {
        method: "POST",
        headers,
        body: JSON.stringify({
          type: validated.type,
          source: validated.source,
          subject: validated.subject,
          severity: validated.severity,
          title: validated.title,
          dedupe_key: validated.dedupeKey,
          payload: validated.payload,
        }),
      });

      if (!response.ok) {
        throw new Error(`Failed emitting Fleet event (${String(response.status)})`);
      }
    },
  };
}
