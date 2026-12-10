import { z } from "zod";

import type { AssistantActiveRun } from "../api/schema.js";

export const ASSISTANT_RUN_LIFECYCLE_EVENTS = [
  "run.started",
  "run.updated",
  "run.tool",
  "run.round",
  "run.ended",
  "run_start",
  "run_started",
  "run_finished",
  "run_cancelled",
  "run_silent",
  "tool_start",
  "tool_done",
] as const;

export const ASSISTANT_MESSAGE_EVENTS = [
  "message.created",
  "message.updated",
  "messages.invalidate",
  "channel_reset",
  "message_created",
  "message_done",
] as const;

export const ASSISTANT_TERMINAL_EVENTS = new Set<string>([
  "run.ended",
  "message.created",
  "messages.invalidate",
  "channel_reset",
  "run_finished",
  "run_cancelled",
  "run_silent",
  "message_created",
  "message_done",
]);

const StreamEventDataSchema = z.object({
  run_id: z.string().optional(),
  event_id: z.number().int().optional(),
  channel_id: z.string().optional(),
  topic_id: z.string().optional(),
  phase: z.string().optional(),
  tool_name: z.string().optional(),
  name: z.string().optional(),
  state: z.string().optional(),
  status: z.string().optional(),
  kind: z.string().optional(),
  round: z.number().int().optional(),
  max_rounds: z.number().int().optional(),
});

export const AssistantStreamEnvelopeSchema = z.object({
  type: z.string().optional(),
  seq: z.number().int().optional(),
  run_id: z.string().optional(),
  channel_id: z.string().optional(),
  topic_id: z.string().optional(),
  data: StreamEventDataSchema.optional(),
});

export type AssistantStreamEnvelope = z.infer<typeof AssistantStreamEnvelopeSchema>;

export function parseAssistantStreamEvent(rawData: string): AssistantStreamEnvelope | null {
  const trimmed = rawData.trim();

  if (trimmed.length === 0) {
    return null;
  }

  try {
    const parsed = AssistantStreamEnvelopeSchema.safeParse(JSON.parse(trimmed));

    if (!parsed.success) {
      return null;
    }

    return parsed.data;
  } catch (err) {
    console.debug("Ignoring malformed assistant SSE payload", err);

    return null;
  }
}

export function eventMatchesChannel(
  parsed: AssistantStreamEnvelope | null,
  activeChannel: string,
): boolean {
  if (parsed === null) {
    return true;
  }

  const eventChannel = parsed.channel_id ?? parsed.data?.channel_id ?? "";

  if (eventChannel.length === 0) {
    return true;
  }

  return eventChannel === activeChannel;
}

const TERMINAL_RUN_END_EVENTS = new Set<string>([
  "run.ended",
  "run_finished",
  "run_cancelled",
  "run_silent",
  "message_done",
  "channel_reset",
]);

const RUN_SNAPSHOT_EVENTS = new Set<string>([
  "run.started",
  "run.updated",
  "run_start",
  "run_started",
]);

function resolveRunID(parsed: AssistantStreamEnvelope | null): string | undefined {
  return parsed?.run_id ?? parsed?.data?.run_id;
}

function mergeRunSnapshot(
  current: AssistantActiveRun | null,
  parsed: AssistantStreamEnvelope | null,
  activeChannel: string,
): AssistantActiveRun {
  const data = parsed?.data;

  return {
    run_id: resolveRunID(parsed) ?? current?.run_id,
    event_id: data?.event_id ?? current?.event_id ?? 0,
    channel_id: parsed?.channel_id ?? data?.channel_id ?? current?.channel_id ?? activeChannel,
    topic_id: parsed?.topic_id ?? data?.topic_id ?? current?.topic_id,
    phase: data?.phase ?? current?.phase ?? "thinking",
    tool_name: data?.tool_name ?? current?.tool_name,
    round: data?.round ?? current?.round,
    max_rounds: data?.max_rounds ?? current?.max_rounds,
  };
}

export function applyAssistantRunEvent(
  current: AssistantActiveRun | null,
  eventType: string,
  parsed: AssistantStreamEnvelope | null,
  activeChannel: string,
): AssistantActiveRun | null {
  if (!eventMatchesChannel(parsed, activeChannel)) {
    return current;
  }

  if (TERMINAL_RUN_END_EVENTS.has(eventType)) {
    const incomingRunID = resolveRunID(parsed);

    if (
      eventType !== "channel_reset" &&
      current?.run_id !== undefined &&
      current.run_id.length > 0 &&
      incomingRunID !== undefined &&
      incomingRunID.length > 0 &&
      incomingRunID !== current.run_id
    ) {
      return current;
    }

    return null;
  }

  if (RUN_SNAPSHOT_EVENTS.has(eventType)) {
    return mergeRunSnapshot(current, parsed, activeChannel);
  }

  if (eventType === "run.tool" || eventType === "tool_start" || eventType === "tool_done") {
    const base = mergeRunSnapshot(current, parsed, activeChannel);
    const isToolStart = eventType === "tool_start" || parsed?.data?.state === "start";

    if (isToolStart) {
      return {
        ...base,
        phase: "tool",
        tool_name: parsed?.data?.name ?? parsed?.data?.tool_name ?? current?.tool_name,
      };
    }

    return {
      ...base,
      phase: "thinking",
      tool_name: undefined,
    };
  }

  if (eventType === "run.delta") {
    if (current === null) {
      return null;
    }

    const deltaKind = parsed?.data?.kind;

    if (deltaKind === "text") {
      return {
        ...current,
        phase: "streaming",
        tool_name: undefined,
      };
    }

    if (deltaKind === "reasoning") {
      return {
        ...current,
        phase: "thinking",
        tool_name: undefined,
      };
    }
  }

  return current;
}

export function formatActiveRunStatus(run: AssistantActiveRun): string {
  const phase = (run.phase ?? "turn").trim();

  if (phase === "tool") {
    if (run.tool_name !== undefined && run.tool_name.length > 0) {
      return `Running tool (${run.tool_name})...`;
    }

    return "Running tool...";
  }

  if (phase === "thinking") {
    return "Thinking...";
  }

  if (phase === "streaming") {
    return "Writing response...";
  }

  if (phase === "routing") {
    return "Routing...";
  }

  if (phase === "approval") {
    return run.tool_name !== undefined && run.tool_name.length > 0
      ? `Waiting for approval (${run.tool_name})...`
      : "Waiting for approval...";
  }

  const toolSuffix =
    run.tool_name !== undefined && run.tool_name.length > 0 ? ` (${run.tool_name})` : "";

  return `Running ${phase || "turn"}${toolSuffix}...`;
}
