import { describe, expect, it } from "vitest";

import { AssistantFeedSchema } from "../src/api/schema.js";
import {
  applyAssistantRunEvent,
  eventMatchesChannel,
  formatActiveRunStatus,
  parseAssistantStreamEvent,
} from "../src/lib/assistantStream.js";

describe("assistantStream", () => {
  it("parses Fleet canonical dotted SSE envelopes and rejects malformed input", () => {
    const parsed = parseAssistantStreamEvent(
      JSON.stringify({
        type: "run.started",
        seq: 42,
        run_id: "run-123",
        channel_id: "general",
        topic_id: "top-1",
        data: {
          run_id: "run-123",
          event_id: 99,
          channel_id: "general",
          topic_id: "top-1",
          phase: "routing",
          round: 1,
          max_rounds: 60,
        },
      }),
    );

    expect(parsed).toEqual({
      type: "run.started",
      seq: 42,
      run_id: "run-123",
      channel_id: "general",
      topic_id: "top-1",
      data: {
        run_id: "run-123",
        event_id: 99,
        channel_id: "general",
        topic_id: "top-1",
        phase: "routing",
        round: 1,
        max_rounds: 60,
      },
    });

    expect(parseAssistantStreamEvent("")).toBeNull();
    expect(parseAssistantStreamEvent("not-json")).toBeNull();
  });

  it("filters events by channel_id while allowing unscoped events", () => {
    expect(eventMatchesChannel(null, "general")).toBe(true);
    expect(eventMatchesChannel({ seq: 1 }, "general")).toBe(true);
    expect(eventMatchesChannel({ channel_id: "general" }, "general")).toBe(true);
    expect(eventMatchesChannel({ channel_id: "other" }, "general")).toBe(false);
    expect(eventMatchesChannel({ data: { channel_id: "other" } }, "general")).toBe(false);
  });

  it("transitions active run state across routing, thinking, tool, streaming, and run.ended", () => {
    const started = applyAssistantRunEvent(
      null,
      "run.started",
      parseAssistantStreamEvent(
        JSON.stringify({
          run_id: "run-1",
          channel_id: "general",
          topic_id: "top-1",
          data: { event_id: 10, phase: "routing" },
        }),
      ),
      "general",
    );

    expect(started).toEqual({
      run_id: "run-1",
      event_id: 10,
      channel_id: "general",
      topic_id: "top-1",
      phase: "routing",
      tool_name: undefined,
      round: undefined,
      max_rounds: undefined,
    });

    const updated = applyAssistantRunEvent(
      started,
      "run.updated",
      parseAssistantStreamEvent(
        JSON.stringify({
          run_id: "run-1",
          channel_id: "general",
          data: { phase: "thinking", round: 1, max_rounds: 60 },
        }),
      ),
      "general",
    );

    expect(updated?.phase).toBe("thinking");

    const toolStarted = applyAssistantRunEvent(
      updated,
      "run.tool",
      parseAssistantStreamEvent(
        JSON.stringify({
          run_id: "run-1",
          channel_id: "general",
          data: { state: "start", name: "web_search" },
        }),
      ),
      "general",
    );

    expect(toolStarted?.phase).toBe("tool");
    expect(toolStarted?.tool_name).toBe("web_search");

    const toolFinished = applyAssistantRunEvent(
      toolStarted,
      "run.tool",
      parseAssistantStreamEvent(
        JSON.stringify({
          run_id: "run-1",
          channel_id: "general",
          data: { state: "done", name: "web_search" },
        }),
      ),
      "general",
    );

    expect(toolFinished?.phase).toBe("thinking");
    expect(toolFinished?.tool_name).toBeUndefined();

    const streaming = applyAssistantRunEvent(
      toolFinished,
      "run.delta",
      parseAssistantStreamEvent(
        JSON.stringify({
          run_id: "run-1",
          channel_id: "general",
          data: { kind: "text" },
        }),
      ),
      "general",
    );

    expect(streaming?.phase).toBe("streaming");

    const ended = applyAssistantRunEvent(
      streaming,
      "run.ended",
      parseAssistantStreamEvent(
        JSON.stringify({
          run_id: "run-1",
          channel_id: "general",
          data: { status: "completed" },
        }),
      ),
      "general",
    );

    expect(ended).toBeNull();
  });

  it("ignores run.ended from a different channel or different run_id", () => {
    const current = {
      run_id: "run-active",
      event_id: 12,
      channel_id: "general",
      phase: "thinking",
    };

    const differentChannel = applyAssistantRunEvent(
      current,
      "run.ended",
      parseAssistantStreamEvent(
        JSON.stringify({
          run_id: "run-active",
          channel_id: "random",
          data: { status: "completed" },
        }),
      ),
      "general",
    );

    expect(differentChannel).toEqual(current);

    const differentRun = applyAssistantRunEvent(
      current,
      "run.ended",
      parseAssistantStreamEvent(
        JSON.stringify({
          run_id: "run-other",
          channel_id: "general",
          data: { status: "completed" },
        }),
      ),
      "general",
    );

    expect(differentRun).toEqual(current);
  });

  it("preserves legacy SSE event compatibility and null active_runs parsing", () => {
    const legacyStarted = applyAssistantRunEvent(
      null,
      "run_started",
      parseAssistantStreamEvent(
        JSON.stringify({
          channel_id: "general",
          data: { event_id: 5, phase: "thinking" },
        }),
      ),
      "general",
    );

    expect(legacyStarted?.phase).toBe("thinking");

    const legacyFinished = applyAssistantRunEvent(
      legacyStarted,
      "run_finished",
      parseAssistantStreamEvent(JSON.stringify({ channel_id: "general" })),
      "general",
    );

    expect(legacyFinished).toBeNull();

    const feedWithNullRuns = AssistantFeedSchema.parse({
      channel: "general",
      messages: [],
      active_run: null,
      active_runs: null,
      queued_count: 0,
    });

    expect(feedWithNullRuns.active_runs).toEqual([]);
  });

  it("formats active run phase labels cleanly", () => {
    expect(
      formatActiveRunStatus({
        event_id: 1,
        channel_id: "general",
        phase: "tool",
        tool_name: "read_file",
      }),
    ).toBe("Running tool (read_file)...");

    expect(
      formatActiveRunStatus({
        event_id: 1,
        channel_id: "general",
        phase: "thinking",
      }),
    ).toBe("Thinking...");

    expect(
      formatActiveRunStatus({
        event_id: 1,
        channel_id: "general",
        phase: "streaming",
      }),
    ).toBe("Writing response...");

    expect(
      formatActiveRunStatus({
        event_id: 1,
        channel_id: "general",
        phase: "approval",
        tool_name: "vault_write",
      }),
    ).toBe("Waiting for approval (vault_write)...");
  });
});
