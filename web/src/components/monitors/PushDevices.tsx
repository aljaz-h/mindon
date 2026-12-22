import { useQueryClient } from "@tanstack/react-query";
import { Smartphone } from "lucide-react";
import { useState } from "react";
import { timeAgo } from "../../lib/format";
import { useNow } from "../../lib/hooks";
import { pushProblem, thisDevice, turnOffPush, turnOnPush } from "../../lib/push";
import { keys, usePush } from "../../lib/queries";
import { canManage, useMe } from "../auth";
import { Button, Card, CardHeader, Pill } from "../ui";

const problems = {
  insecure: "Push needs HTTPS. Open Mindon through your reverse proxy's https:// address to turn it on.",
  ios: "On an iPhone or iPad, first add Mindon to the Home Screen (Share → Add to Home Screen), then open it from there and come back to this page.",
  unsupported: "This browser doesn't support push notifications.",
};

/** The signed-in person's phones and browsers with push notifications. */
export function PushDevicesCard() {
  const qc = useQueryClient();
  const push = usePush();
  const me = useMe();
  const now = useNow(30_000);
  const [busy, setBusy] = useState(0);
  const [error, setError] = useState("");
  const [done, setDone] = useState("");
  const devices = push.data?.devices ?? [];
  const here = devices.find((d) => d.id === thisDevice());
  const problem = pushProblem();

  async function run(id: number, fn: () => Promise<unknown>, ok: string) {
    setBusy(id);
    setError("");
    setDone("");
    try {
      await fn();
      setDone(ok);
    } catch (e) {
      setError(e instanceof Error ? e.message : "Something went wrong");
    } finally {
      setBusy(0);
      qc.invalidateQueries({ queryKey: keys.push });
      qc.invalidateQueries({ queryKey: keys.channels });
    }
  }

  return (
    <Card>
      <CardHeader
        title="Push on this device"
        subtitle="Alerts on your phone or desktop, without another app. Messages are encrypted from the hub to the device."
        right={
          !here &&
          !problem && (
            <Button size="sm" disabled={busy !== 0 || !push.data} onClick={() => run(-1, turnOnPush, "Push is on. A first notification is on its way.")}>
              <Smartphone size={15} /> {busy === -1 ? "Turning on…" : "Turn on"}
            </Button>
          )
        }
      />
      <div className="px-6 pb-5">
        {problem && <p className="text-[15px] text-muted">{problems[problem]}</p>}
        {devices.length > 0 && (
          <ul className={problem ? "mt-3" : undefined}>
            {devices.map((d) => (
              <li key={d.id} className="flex flex-wrap items-center gap-3 border-t border-divider py-3 first:border-t-0">
                <span className="font-medium">{d.name}</span>
                {d.id === here?.id && <Pill tone="info">this device</Pill>}
                <span className="text-sm text-muted">{d.lastSentAt ? `last sent ${timeAgo(d.lastSentAt, now)}` : `added ${timeAgo(d.createdAt, now)}`}</span>
                <Button size="sm" variant="ghost" className="ml-auto" disabled={busy !== 0} aria-label={`Turn off push on ${d.name}`} onClick={() => run(d.id, () => turnOffPush(d.id), "Push is off on that device.")}>
                  Turn off
                </Button>
              </li>
            ))}
          </ul>
        )}
        {devices.length > 0 && push.data && !push.data.channel && (
          <p className="mt-2 text-sm text-warn">
            {canManage(me.data) ? "No push channel is on, so alerts don't reach devices yet: add or enable one below." : "No push channel is on, so alerts don't reach devices yet. Ask an admin to add one."}
          </p>
        )}
        {error && (
          <p role="alert" className="mt-2 text-sm text-bad">
            {error}
          </p>
        )}
        {done && (
          <p role="status" className="mt-2 text-sm text-ok">
            {done}
          </p>
        )}
      </div>
    </Card>
  );
}
