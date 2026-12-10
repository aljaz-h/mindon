// A shell in a container: xterm.js over a WebSocket. Loaded on demand so
// the terminal library is not part of the main bundle.
import { FitAddon } from "@xterm/addon-fit";
import { Terminal as XTerm } from "@xterm/xterm";
import "@xterm/xterm/css/xterm.css";
import { useEffect, useRef, useState } from "react";
import { Button } from "./ui";

export default function Terminal({ containerId, onClose }: { containerId: number; onClose: () => void }) {
  const ref = useRef<HTMLDivElement>(null);
  const [state, setState] = useState<"connecting" | "open" | "closed">("connecting");
  const [message, setMessage] = useState("");

  useEffect(() => {
    const el = ref.current;
    if (!el) return;
    const term = new XTerm({
      fontFamily: '"JetBrains Mono Variable", ui-monospace, monospace',
      fontSize: 14,
      cursorBlink: true,
      theme: { background: "#0a0a0b", foreground: "#f4f4f5", cursor: "#60a5fa", selectionBackground: "#60a5fa44" },
    });
    const fit = new FitAddon();
    term.loadAddon(fit);
    term.open(el);
    fit.fit();
    term.focus();

    const proto = location.protocol === "https:" ? "wss:" : "ws:";
    const ws = new WebSocket(`${proto}//${location.host}/api/containers/${containerId}/shell?cols=${term.cols}&rows=${term.rows}`);
    ws.binaryType = "arraybuffer";
    let opened = false;
    const enc = new TextEncoder();
    ws.onopen = () => {
      opened = true;
      setState("open");
    };
    ws.onmessage = (ev) => {
      if (typeof ev.data === "string") {
        try {
          const m = JSON.parse(ev.data) as { type: string; code: number; reason?: string };
          if (m.type === "exit") setMessage(m.reason ? `Session ended: ${m.reason}` : `Session ended (exit code ${m.code}).`);
        } catch {
          /* ignore */
        }
        return;
      }
      term.write(new Uint8Array(ev.data as ArrayBuffer));
    };
    ws.onclose = (ev) => {
      setState("closed");
      if (!opened) setMessage(ev.reason || "Could not open a shell. Check that container actions are on for this server and that the container is running.");
      else setMessage((m) => m || "Connection closed.");
    };
    const data = term.onData((d) => ws.readyState === WebSocket.OPEN && ws.send(enc.encode(d)));
    const resize = () => {
      fit.fit();
      if (ws.readyState === WebSocket.OPEN) ws.send(JSON.stringify({ type: "resize", cols: term.cols, rows: term.rows }));
    };
    const ro = new ResizeObserver(resize);
    ro.observe(el);
    return () => {
      ro.disconnect();
      data.dispose();
      ws.close();
      term.dispose();
    };
  }, [containerId]);

  return (
    <div className="mt-4">
      <div ref={ref} className="h-[60vh] overflow-hidden rounded-lg border border-border bg-[#0a0a0b] p-2" aria-label="Terminal" />
      <div className="mt-3 flex items-center justify-between gap-4">
        <p className="text-sm text-muted" role="status">
          {state === "connecting" ? "Connecting…" : state === "open" && !message ? "Connected. Type exit or close this window to end the session." : message}
        </p>
        <Button onClick={onClose}>Close</Button>
      </div>
    </div>
  );
}
