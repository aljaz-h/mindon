// Subscribes a log pane to a container's live tail over the shared socket.
import { useEffect, useRef, useState } from "react";
import { live } from "./live";
import { LogBuffer, type WireLine } from "./logs";

export type StreamStatus = "idle" | "connecting" | "live" | "ended" | "error";

interface Chunk {
  sub: string;
  lines: WireLine[];
  end?: boolean;
  error?: string;
  dropped?: number;
}

let seq = 0;

/**
 * Opens a tail (first `tail` lines, then follow) for a container. The buffer
 * is mutated in place; `version` changes whenever it does. The stream
 * resumes after the socket reconnects or the container starts again,
 * continuing from the last line it saw.
 */
export function useLogStream(containerId: number | null, running: boolean, tail = 300, since = 0) {
  const bufRef = useRef(new LogBuffer());
  const [version, setVersion] = useState(0);
  const [status, setStatus] = useState<StreamStatus>("idle");
  const [error, setError] = useState("");
  const [dropped, setDropped] = useState(0);
  const subRef = useRef("");
  const statusRef = useRef<StreamStatus>("idle");
  const attempts = useRef(0);
  // Set while a resumed stream may still repeat lines from before it: the
  // hub starts from this time, so only older lines are repeats. Cleared by
  // the first lines that arrive; after that every line is new, even one that
  // shares a millisecond with the previous or arrives out of order (stderr
  // just behind stdout).
  const resumeFrom = useRef(0);

  const set = (s: StreamStatus) => {
    statusRef.current = s;
    setStatus(s);
  };

  // (Re)subscribe from the last line seen, or with a fresh tail.
  const open = () => {
    if (!containerId) return;
    const buf = bufRef.current;
    // From a start time: the last 5,000 lines since then, then follow.
    const msg: Record<string, unknown> = { type: "logs.subscribe", sub: subRef.current, containerId, tail: since ? 5000 : tail };
    if (buf.lastTs > 0) msg.since = buf.lastTs + 1;
    else if (since) msg.since = since;
    resumeFrom.current = buf.lastTs > 0 ? buf.lastTs + 1 : 0;
    set("connecting");
    live.send(msg);
  };

  useEffect(() => {
    bufRef.current = new LogBuffer();
    setVersion((v) => v + 1);
    setDropped(0);
    setError("");
    if (!containerId) {
      set("idle");
      return;
    }
    const sub = `p${++seq}`;
    subRef.current = sub;
    const off = live.subscribe((m) => {
      if (m.type !== "logs.chunk") return;
      const c = m.payload as Chunk;
      if (c.sub !== sub) return;
      if (c.lines.length) {
        const from = resumeFrom.current;
        resumeFrom.current = 0;
        bufRef.current.add(from ? c.lines.filter((l) => l.ts >= from) : c.lines);
        setVersion(bufRef.current.version);
      }
      if (c.dropped) setDropped((d) => d + (c.dropped ?? 0));
      if (c.end) {
        set(c.error ? "error" : "ended");
        setError(c.error ?? "");
      } else if (statusRef.current !== "live") {
        attempts.current = 0;
        set("live");
      }
    });
    const offStatus = live.onStatus((s) => {
      if (s === "open") open();
    });
    if (live.status === "open") open();
    else set("connecting");
    return () => {
      off();
      offStatus();
      live.send({ type: "logs.unsubscribe", sub });
    };
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [containerId, tail, since]);

  // A container that starts again resumes its ended stream.
  useEffect(() => {
    if (running && (statusRef.current === "ended" || statusRef.current === "error")) {
      const t = setTimeout(open, Math.min(30_000, 1500 * 2 ** attempts.current++));
      return () => clearTimeout(t);
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [running, status]);

  return { buffer: bufRef.current, version, status, error, dropped };
}
