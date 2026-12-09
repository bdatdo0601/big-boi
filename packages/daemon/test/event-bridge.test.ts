import { describe, expect, it } from "vitest";

import { openBigBoiDatabase } from "../src/db/database.js";
import { BigBoiRepository } from "../src/db/repositories.js";
import { projectFleetEventsToPublic, type RawFleetBusEvent } from "../src/fleet/event-bridge.js";

describe("Fleet Event Bus default-deny public projector", () => {
  it("projects only allowlisted public events and drops work repos and private items", () => {
    const db = openBigBoiDatabase(":memory:");
    const repo = new BigBoiRepository(db);

    const rawEvents: RawFleetBusEvent[] = [
      {
        id: 101,
        type: "github.pr.merged",
        source: "github",
        repo: "work-org/private-work-repo",
        title: "Merged internal work PR",
        tags: ["work"],
        timestamp: "2026-12-09T12:00:00Z",
      },
      {
        id: 102,
        type: "bigboi.reference.saved",
        source: "plugin:big-boi",
        title: "Saved private article",
        tags: [],
        visibility: "private",
        timestamp: "2026-12-09T12:01:00Z",
      },
      {
        id: 103,
        type: "github.pr.merged",
        source: "github",
        repo: "bdatdo0601/big-boi",
        title: "Merged v2 rebuild PR",
        url: "https://github.com/bdatdo0601/big-boi/pull/200",
        tags: ["oss"],
        timestamp: "2026-12-09T12:02:00Z",
      },
      {
        id: 104,
        type: "bigboi.post.published",
        source: "plugin:big-boi",
        title: "Published Big Boi v2",
        url: "https://datbdo.com/blogs/big-boi-v2",
        tags: ["aws"],
        visibility: "public",
        timestamp: "2026-12-09T12:03:00Z",
      },
    ];

    const result = projectFleetEventsToPublic(rawEvents, repo);

    expect(result.lastCursor).toBe(104);
    expect(result.projected).toHaveLength(2);
    expect(result.projected.map((e) => e.id)).toEqual(["pub-evt-103", "pub-evt-104"]);
    expect(repo.getKvState("fleet:events:cursor")).toBe("104");
    expect(repo.listPublicEvents(10)).toHaveLength(2);

    db.close();
  });
});
