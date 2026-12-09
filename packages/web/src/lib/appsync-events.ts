import { AppSyncPublicMessageSchema, type AppSyncPublicMessage } from "@big-boi/schema";
import { z } from "zod";

export interface AppSyncClientConfig {
  readonly realtimeDns: string;
  readonly httpDns: string;
  readonly apiKey: string;
  readonly channel: string;
}

const AppSyncDataFrameSchema = z.object({
  type: z.string(),
  event: z.string().optional(),
});

export function buildAppSyncSubprotocolHeader(httpDns: string, apiKey: string): string {
  const authHeader = {
    host: httpDns,
    "x-api-key": apiKey,
  };

  const encoded = btoa(JSON.stringify(authHeader))
    .replace(/\+/g, "-")
    .replace(/\//g, "_")
    .replace(/=+$/, "");

  return `header-${encoded}`;
}

export function parseAppSyncEventFrame(rawData: string): AppSyncPublicMessage | null {
  try {
    const frame = AppSyncDataFrameSchema.safeParse(JSON.parse(rawData));

    if (!frame.success || frame.data.type !== "data" || frame.data.event === undefined) {
      return null;
    }

    const parsedMessage = AppSyncPublicMessageSchema.safeParse(JSON.parse(frame.data.event));

    return parsedMessage.success ? parsedMessage.data : null;
  } catch (error) {
    console.warn("Unable to parse AppSync Events WebSocket frame", error);

    return null;
  }
}

export function subscribeAppSyncEvents(
  config: AppSyncClientConfig,
  onMessage: (message: AppSyncPublicMessage) => void,
  onStatus?: (connected: boolean) => void,
): () => void {
  if (
    config.realtimeDns.length === 0 ||
    config.httpDns.length === 0 ||
    config.apiKey.length === 0
  ) {
    onStatus?.(false);

    return () => {};
  }

  let closed = false;
  let socket: WebSocket | null = null;
  let reconnectTimer: ReturnType<typeof setTimeout> | undefined;

  const connect = (): void => {
    if (closed) {
      return;
    }

    const headerProto = buildAppSyncSubprotocolHeader(config.httpDns, config.apiKey);
    socket = new WebSocket(`wss://${config.realtimeDns}/event/realtime`, [
      "aws-appsync-event-ws",
      headerProto,
    ]);

    socket.onopen = () => {
      socket?.send(JSON.stringify({ type: "connection_init" }));
    };

    socket.onmessage = (evt) => {
      const rawText = z.string().safeParse(evt.data);

      if (!rawText.success) {
        return;
      }

      const frame = AppSyncDataFrameSchema.safeParse(JSON.parse(rawText.data));

      if (!frame.success) {
        return;
      }

      if (frame.data.type === "connection_ack") {
        onStatus?.(true);
        socket?.send(
          JSON.stringify({
            type: "subscribe",
            id: `sub-${Date.now()}`,
            channel: config.channel,
            authorization: {
              host: config.httpDns,
              "x-api-key": config.apiKey,
            },
          }),
        );

        return;
      }

      const message = parseAppSyncEventFrame(rawText.data);

      if (message !== null) {
        onMessage(message);
      }
    };

    socket.onclose = () => {
      onStatus?.(false);

      if (!closed) {
        reconnectTimer = setTimeout(connect, 4000);
      }
    };

    socket.onerror = () => {
      socket?.close();
    };
  };

  connect();

  return () => {
    closed = true;

    if (reconnectTimer !== undefined) {
      clearTimeout(reconnectTimer);
    }

    socket?.close();
  };
}
