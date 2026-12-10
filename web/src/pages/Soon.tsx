import type { ReactNode } from "react";
import { PageHeader } from "../components/PageHeader";
import { Card, EmptyState } from "../components/ui";

export function SoonPage({ title, icon, children }: { title: string; icon: ReactNode; children: ReactNode }) {
  return (
    <>
      <PageHeader title={title} />
      <Card>
        <EmptyState icon={icon} title={`${title} are coming soon`}>
          {children}
        </EmptyState>
      </Card>
    </>
  );
}
