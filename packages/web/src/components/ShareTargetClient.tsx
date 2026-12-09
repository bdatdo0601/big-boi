import { BookmarkPlus, CheckCircle2, KeyRound } from "lucide-react";
import { useEffect, useState } from "react";

const TOKEN_STORAGE_KEY = "bigboi_ingest_device_token";

export function ShareTargetClient() {
  const [url, setUrl] = useState("");
  const [title, setTitle] = useState("");
  const [text, setText] = useState("");
  const [tagsText, setTagsText] = useState("");
  const [visibility, setVisibility] = useState<"private" | "public">("private");
  const [deviceToken, setDeviceToken] = useState("");
  const [statusMessage, setStatusMessage] = useState("");
  const [submitting, setSubmitting] = useState(false);

  useEffect(() => {
    const params = new URLSearchParams(window.location.search);
    setUrl(params.get("url") ?? "");
    setTitle(params.get("title") ?? "");
    setText(params.get("text") ?? "");
    const saved = window.localStorage.getItem(TOKEN_STORAGE_KEY);

    if (saved !== null) {
      setDeviceToken(saved);
    }
  }, []);

  async function handleSubmit(event: React.FormEvent<HTMLFormElement>) {
    event.preventDefault();
    setSubmitting(true);
    setStatusMessage("");

    try {
      if (deviceToken.trim().length > 0) {
        window.localStorage.setItem(TOKEN_STORAGE_KEY, deviceToken.trim());
      }

      const tags = tagsText
        .split(",")
        .map((t) => t.trim())
        .filter((t) => t.length > 0);

      const response = await fetch("/api/ingest/share", {
        method: "POST",
        headers: {
          "content-type": "application/json",
          authorization: `Bearer ${deviceToken.trim()}`,
        },
        body: JSON.stringify({
          url: url.trim().length > 0 ? url.trim() : undefined,
          title: title.trim().length > 0 ? title.trim() : undefined,
          text: text.trim().length > 0 ? text.trim() : undefined,
          tags,
          visibility,
          sharedAt: new Date().toISOString(),
        }),
      });

      if (!response.ok) {
        setStatusMessage(`Share failed (${String(response.status)}): check your device token.`);

        return;
      }

      setStatusMessage("Queued for Lighthouse processing!");
    } catch (error) {
      setStatusMessage(error instanceof Error ? error.message : "Share request failed");
    } finally {
      setSubmitting(false);
    }
  }

  return (
    <form
      onSubmit={(e) => void handleSubmit(e)}
      className="mx-auto max-w-xl space-y-4 rounded-xl border border-border bg-card p-6 shadow-xl"
    >
      <div className="flex items-center gap-2">
        <BookmarkPlus className="h-5 w-5 text-primary" />
        <h1 className="text-2xl font-bold text-primary">Share to Big Boi</h1>
      </div>

      <div className="space-y-2">
        <label className="block text-xs font-medium text-muted-foreground">URL</label>
        <input
          value={url}
          onChange={(e) => setUrl(e.target.value)}
          placeholder="https://..."
          className="w-full rounded border border-border bg-popover px-3 py-2 text-sm text-popover-foreground"
        />
      </div>

      <div className="space-y-2">
        <label className="block text-xs font-medium text-muted-foreground">Title</label>
        <input
          value={title}
          onChange={(e) => setTitle(e.target.value)}
          placeholder="Title"
          className="w-full rounded border border-border bg-popover px-3 py-2 text-sm text-popover-foreground"
        />
      </div>

      <div className="space-y-2">
        <label className="block text-xs font-medium text-muted-foreground">
          Note / Highlighted Text
        </label>
        <textarea
          value={text}
          onChange={(e) => setText(e.target.value)}
          rows={4}
          className="w-full rounded border border-border bg-popover p-3 text-sm text-popover-foreground"
        />
      </div>

      <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
        <input
          value={tagsText}
          onChange={(e) => setTagsText(e.target.value)}
          placeholder="Tags (comma-separated)"
          className="rounded border border-border bg-popover px-3 py-2 text-sm text-popover-foreground"
        />
        <select
          value={visibility}
          onChange={(e) => setVisibility(e.target.value === "public" ? "public" : "private")}
          className="rounded border border-border bg-popover px-3 py-2 text-sm text-popover-foreground"
        >
          <option value="private">Private (default)</option>
          <option value="public">Public</option>
        </select>
      </div>

      <div className="space-y-1">
        <label className="flex items-center gap-1.5 text-xs font-medium text-muted-foreground">
          <KeyRound className="h-3.5 w-3.5" />
          Off-VPN Device Token (stored locally on this device)
        </label>
        <input
          type="password"
          value={deviceToken}
          onChange={(e) => setDeviceToken(e.target.value)}
          placeholder="Bearer device token"
          className="w-full rounded border border-border bg-popover px-3 py-2 text-sm text-popover-foreground"
        />
      </div>

      {statusMessage.length > 0 && (
        <p className="flex items-center gap-1.5 text-xs font-medium text-success">
          <CheckCircle2 className="h-4 w-4" />
          {statusMessage}
        </p>
      )}

      <button
        type="submit"
        disabled={submitting}
        className="w-full cursor-pointer rounded-xl bg-secondary px-4 py-2 text-sm font-semibold text-secondary-foreground shadow-lg hover:opacity-90 disabled:opacity-50"
      >
        {submitting ? "Sending..." : "Save Reference"}
      </button>
    </form>
  );
}
