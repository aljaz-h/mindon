import { Server } from "lucide-react";
import { useAddServer } from "../components/AddServer";
import { canManage, useMe } from "../components/auth";
import { PageHeader } from "../components/PageHeader";
import { SystemsTable, SystemsTableSkeleton } from "../components/SystemsTable";
import { Button, Card, EmptyState, ErrorBox } from "../components/ui";
import { useNow } from "../lib/hooks";
import { useOverview } from "../lib/queries";

export function ServersPage() {
  const q = useOverview();
  const now = useNow();
  const addServer = useAddServer();
  const me = useMe();
  const systems = q.data?.systems ?? [];
  const online = systems.filter((s) => s.status === "online").length;
  return (
    <>
      <PageHeader title="Servers" subtitle={q.data ? `${online} of ${systems.filter((s) => s.status !== "pending").length} online` : " "} />
      {q.error && <ErrorBox error={q.error} />}
      <Card>
        {!q.data ? (
          <SystemsTableSkeleton />
        ) : systems.length === 0 ? (
          <EmptyState
            icon={<Server size={28} />}
            title="No servers yet"
            action={canManage(me.data) && <Button variant="primary" onClick={addServer.open}>Add server</Button>}
          >
            Add a machine with one command. The agent dials out to Mindon, so no ports need to be opened.
          </EmptyState>
        ) : (
          <SystemsTable systems={systems} now={now} />
        )}
      </Card>
    </>
  );
}
