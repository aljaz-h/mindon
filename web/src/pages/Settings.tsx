import { useNavigate } from "@tanstack/react-router";
import { clsx } from "clsx";
import { canManage, useMe, useSetupStatus } from "../components/auth";
import { AuditCard, LogAlertsCard, LogStorageCard } from "../components/LogSettings";
import { ChannelsCard } from "../components/monitors/Channels";
import { PushDevicesCard } from "../components/monitors/PushDevices";
import { PageHeader } from "../components/PageHeader";
import { AboutCard, AgentsCard } from "../components/settings/About";
import { AccountCard, ApiKeysCard, TwoFactorCard } from "../components/settings/Account";
import { BackupsCard } from "../components/settings/Backups";
import { ImageUpdateSettingsCard, RegistriesCard } from "../components/settings/Updates";
import { UsersCard } from "../components/settings/Users";
import { LogViewerCards } from "../components/settings/LogViewer";
import { SecurityCards } from "../components/settings/Security";
import { Card, CardHeader, Kbd } from "../components/ui";
import { t, type MessageKey } from "../i18n";

export const settingsTabs = ["account", "viewer", "api", "security", "users", "notifications", "logs", "updates", "backups", "agents", "audit", "about"] as const;
export type SettingsTab = (typeof settingsTabs)[number];
const adminOnly: SettingsTab[] = ["security", "users", "updates", "backups", "audit"];

/** The menu, grouped: what's yours (this account, this browser), what's
 * shared by the whole hub, and about. */
const groups: { label?: MessageKey; tabs: SettingsTab[] }[] = [
  { label: "settings.group.you", tabs: ["account", "viewer", "api"] },
  { label: "settings.group.hub", tabs: ["security", "users", "notifications", "logs", "updates", "backups", "agents", "audit"] },
  { tabs: ["about"] },
];

function Shortcuts() {
  const rows: [string[], string][] = [
    [["⌘K", "Ctrl K"], "Search, jump anywhere and run actions"],
    [["g", "o"], "Go to overview"],
    [["g", "s"], "Go to servers"],
    [["g", "c"], "Go to containers"],
    [["g", "l"], "Go to logs"],
    [["g", "m"], "Go to monitors"],
    [["g", "i"], "Go to incidents"],
    [["/"], "Search the focused log pane"],
    [["Ctrl F"], "Search the logs too (can be turned off under Log viewer)"],
  ];
  return (
    <Card>
      <CardHeader title="Keyboard shortcuts" />
      <dl className="grid grid-cols-[auto_1fr] gap-x-6 gap-y-3 px-6 pb-6 text-[15px]">
        {rows.map(([k, label]) => (
          <div key={label} className="contents">
            <dt>
              {k[0] === "⌘K" ? (
                <>
                  <Kbd>⌘K</Kbd> / <Kbd>Ctrl K</Kbd>
                </>
              ) : (
                k.map((x) => (
                  <span key={x}>
                    <Kbd>{x}</Kbd>{" "}
                  </span>
                ))
              )}
            </dt>
            <dd className="text-muted">{label}</dd>
          </div>
        ))}
      </dl>
    </Card>
  );
}

export function SettingsPage({ tab }: { tab: SettingsTab }) {
  const me = useMe();
  const setup = useSetupStatus();
  const navigate = useNavigate();
  const admin = canManage(me.data);
  const tabs = settingsTabs.filter((x) => admin || !adminOnly.includes(x));
  const active = tabs.includes(tab) ? tab : "account";
  const go = (x: SettingsTab) => navigate({ to: "/settings", search: x === "account" ? {} : { tab: x } });
  return (
    <>
      <PageHeader title={t("settings.title")} subtitle={t("settings.subtitle")} actions={false} />
      <div className="flex flex-col gap-6 md:flex-row md:items-start md:gap-10">
        <label className="md:hidden">
          <span className="sr-only">{t("settings.title")}</span>
          <select value={active} onChange={(e) => go(e.target.value as SettingsTab)} className="h-11 w-full rounded-lg border border-border bg-card px-3 text-[15px]">
            {groups.map((g, i) => (
              <optgroup key={i} label={g.label ? t(g.label) : " "}>
                {g.tabs
                  .filter((x) => tabs.includes(x))
                  .map((x) => (
                    <option key={x} value={x}>
                      {t(`settings.tab.${x}` as MessageKey)}
                    </option>
                  ))}
              </optgroup>
            ))}
          </select>
        </label>
        <nav aria-label={t("settings.title")} className="sticky top-6 hidden w-52 shrink-0 md:block">
          {groups.map((g, i) => {
            const items = g.tabs.filter((x) => tabs.includes(x));
            if (!items.length) return null;
            return (
              <div key={i} className={clsx(i > 0 && "mt-3 border-t border-divider pt-3")}>
                {g.label && <p className="px-3 pb-1 text-[12px] font-medium uppercase tracking-wider text-muted">{t(g.label)}</p>}
                <ul className="space-y-0.5">
                  {items.map((x) => (
                    <li key={x}>
                      <button
                        type="button"
                        aria-current={active === x ? "page" : undefined}
                        onClick={() => go(x)}
                        className={clsx(
                          "w-full rounded-lg px-3 py-2 text-left text-[15px]",
                          active === x ? "bg-[#18181b] font-medium text-text" : "text-muted hover:bg-card-hover hover:text-text",
                        )}
                      >
                        {t(`settings.tab.${x}` as MessageKey)}
                      </button>
                    </li>
                  ))}
                </ul>
              </div>
            );
          })}
        </nav>
        <section id="settings-panel" aria-label={t(`settings.tab.${active}` as MessageKey)} className="grid min-w-0 max-w-4xl flex-1 grid-cols-[minmax(0,1fr)] gap-6">
          {active === "account" && (
            <>
              <AccountCard />
              <TwoFactorCard />
              <Shortcuts />
            </>
          )}
          {active === "users" && <UsersCard sso={!!setup.data?.sso} />}
          {active === "notifications" && (
            <>
              <PushDevicesCard />
              <ChannelsCard />
            </>
          )}
          {active === "logs" && (
            <>
              <LogStorageCard />
              <LogAlertsCard />
            </>
          )}
          {active === "updates" && (
            <>
              <ImageUpdateSettingsCard />
              <RegistriesCard />
            </>
          )}
          {active === "backups" && <BackupsCard />}
          {active === "agents" && <AgentsCard />}
          {active === "api" && <ApiKeysCard />}
          {active === "audit" && <AuditCard />}
          {active === "about" && <AboutCard />}
          {active === "security" && <SecurityCards />}
          {active === "viewer" && <LogViewerCards />}
        </section>
      </div>
    </>
  );
}
