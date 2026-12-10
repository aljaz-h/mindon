import { useNavigate } from "@tanstack/react-router";
import { clsx } from "clsx";
import { canManage, useMe, useSetupStatus } from "../components/auth";
import { AuditCard, LogAlertsCard, LogStorageCard } from "../components/LogSettings";
import { ChannelsCard } from "../components/monitors/Channels";
import { PageHeader } from "../components/PageHeader";
import { AboutCard, AgentsCard } from "../components/settings/About";
import { AccountCard, ApiKeysCard, TwoFactorCard } from "../components/settings/Account";
import { BackupsCard } from "../components/settings/Backups";
import { ImageUpdateSettingsCard, RegistriesCard } from "../components/settings/Updates";
import { UsersCard } from "../components/settings/Users";
import { Card, CardHeader, Kbd } from "../components/ui";
import { t, type MessageKey } from "../i18n";

export const settingsTabs = ["account", "users", "notifications", "logs", "updates", "backups", "agents", "api", "audit", "about"] as const;
export type SettingsTab = (typeof settingsTabs)[number];
const adminOnly: SettingsTab[] = ["users", "updates", "backups", "audit"];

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
  return (
    <>
      <PageHeader title={t("settings.title")} actions={false} />
      <div role="tablist" aria-label={t("settings.title")} className="-mx-1 mb-6 flex gap-1 overflow-x-auto border-b border-divider px-1">
        {tabs.map((x) => (
          <button
            key={x}
            type="button"
            role="tab"
            id={`settings-tab-${x}`}
            aria-selected={active === x}
            aria-controls="settings-panel"
            onClick={() => navigate({ to: "/settings", search: x === "account" ? {} : { tab: x } })}
            className={clsx(
              "-mb-px shrink-0 whitespace-nowrap border-b-2 px-4 py-2.5 text-[15px]",
              active === x ? "border-accent font-medium text-text" : "border-transparent text-muted hover:text-text",
            )}
          >
            {t(`settings.tab.${x}` as MessageKey)}
          </button>
        ))}
      </div>
      <div id="settings-panel" role="tabpanel" aria-labelledby={`settings-tab-${active}`} className="grid max-w-5xl gap-6">
        {active === "account" && (
          <>
            <AccountCard />
            <TwoFactorCard />
            <Shortcuts />
          </>
        )}
        {active === "users" && <UsersCard sso={!!setup.data?.sso} />}
        {active === "notifications" && <ChannelsCard />}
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
      </div>
    </>
  );
}
