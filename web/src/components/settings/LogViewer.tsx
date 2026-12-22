import { clsx } from "clsx";
import type { ReactNode } from "react";
import { type LogPrefs, setLogPrefs, useLogPrefs } from "../../lib/logPrefs";
import { LogPreview } from "../logs/LogPane";
import { Switch } from "../Modal";
import { Card, CardHeader } from "../ui";

/** A row of mutually exclusive choices. */
function Choice<T extends string>({ label, hint, value, options, onChange }: { label: string; hint?: string; value: T; options: [T, string][]; onChange: (v: T) => void }) {
  return (
    <div className="flex flex-wrap items-center justify-between gap-3 border-t border-divider px-6 py-4 first:border-t-0">
      <div>
        <p className="font-medium">{label}</p>
        {hint && <p className="text-sm text-muted">{hint}</p>}
      </div>
      <div role="radiogroup" aria-label={label} className="flex max-w-full flex-wrap rounded-lg border border-border bg-input p-0.5">
        {options.map(([v, text]) => (
          <button
            key={v}
            type="button"
            role="radio"
            aria-checked={value === v}
            onClick={() => onChange(v)}
            className={clsx("rounded-md px-3 py-1.5 text-sm", value === v ? "bg-[#27272a] font-medium text-text" : "text-muted hover:text-text")}
          >
            {text}
          </button>
        ))}
      </div>
    </div>
  );
}

function Toggle({ prefs, k, label, hint, disabled }: { prefs: LogPrefs; k: keyof LogPrefs; label: string; hint: ReactNode; disabled?: boolean }) {
  return (
    <div className="border-t border-divider px-6 py-4 first:border-t-0">
      <Switch checked={prefs[k] as boolean} disabled={disabled} onChange={(v) => setLogPrefs({ [k]: v })} label={label} hint={hint} />
    </div>
  );
}

/** Settings → Log viewer: how lines and the container list look, with a
 * live preview. Saved in this browser only. */
export function LogViewerCards() {
  const p = useLogPrefs();
  return (
    <>
      <Card>
        <CardHeader title="Preview" subtitle="Changes apply right away, here and in every log pane. Saved in this browser." />
        <div className="px-6 pb-6">
          <LogPreview prefs={p} />
        </div>
      </Card>
      <Card>
        <CardHeader title="Lines" />
        <div className="pb-2">
          <Choice label="Font size" value={p.fontSize} options={[["sm", "Small"], ["md", "Medium"], ["lg", "Large"]]} onChange={(v) => setLogPrefs({ fontSize: v })} />
          <Choice
            label="Level"
            hint="A word, or just a coloured dot"
            value={p.levelDot ? "dot" : "word"}
            options={[["word", "Word"], ["dot", "Dot"]]}
            onChange={(v) => setLogPrefs({ levelDot: v === "dot" })}
          />
          <Toggle prefs={p} k="readable" label="Readable JSON" hint="Lead a JSON line with its message and dim the other fields." />
          <Toggle prefs={p} k="colors" label="App colours" hint="Show the colours an app writes in its own logs. Live logs only: stored lines are plain text." />
          <Toggle prefs={p} k="wrap" label="Soft wrap" hint="Wrap long lines instead of scrolling sideways." />
          <Toggle prefs={p} k="compact" label="Compact" hint="Tighter rows, so more lines fit." />
          <Toggle prefs={p} k="highlightErrors" label="Highlight error rows" hint="The level keeps its colour either way." />
          <Toggle prefs={p} k="fold" label="Fold repeated lines" hint="The same line several times in a row shows once, with how many times." />
          <Toggle prefs={p} k="streamLabels" label="Show stdout and stderr" hint="Mark each line with the stream it came from." />
        </div>
      </Card>
      <Card>
        <CardHeader title="Time" />
        <div className="pb-2">
          <Toggle prefs={p} k="timestamps" label="Show timestamps" hint="When each line was written, in your time zone." />
          <Choice label="Time format" value={p.timeFormat} options={[["24h", "24-hour"], ["12h", "12-hour"]]} onChange={(v) => setLogPrefs({ timeFormat: v })} />
          <Toggle prefs={p} k="showDate" label="Show the date" hint="Date as well as time, handy for stored logs." disabled={!p.timestamps} />
          <Choice
            label="Date format"
            value={p.dateFormat}
            options={[
              ["auto", "Browser"],
              ["iso", "2026-12-18"],
              ["dmy", "18/12/2026"],
              ["mdy", "12/18/2026"],
            ]}
            onChange={(v) => setLogPrefs({ dateFormat: v })}
          />
        </div>
      </Card>
      <Card>
        <CardHeader title="Container list and keys" />
        <div className="pb-2">
          <Toggle prefs={p} k="showStopped" label="Show stopped containers" hint="Hidden ones still show while selected or searched for." />
          <Toggle prefs={p} k="groupStacks" label="Group by stack" hint="By Compose project, Swarm stack, the mindon.group label, or a shared name." />
          <Toggle prefs={p} k="appIcons" label="App icons" hint="From the icons bundled with Mindon, never fetched from the internet." />
          <Toggle prefs={p} k="singleKeys" label="Single-key shortcuts" hint="P pins, D downloads, C copies and I inspects the container you're reading. Never while typing." />
          <Toggle prefs={p} k="ctrlF" label="Search logs with Ctrl+F" hint="Replaces the browser's find while you read logs; / always works too." />
        </div>
      </Card>
    </>
  );
}
