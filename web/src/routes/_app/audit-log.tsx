import { createFileRoute, redirect } from "@tanstack/react-router";
import { AuditLog } from "@/components/audit-log";
import { PageContainer, PageHeader } from "@/components/page-layout";

export const Route = createFileRoute("/_app/audit-log")({
  beforeLoad: ({ context }) => {
    if (context.user.role !== "admin") {
      throw redirect({ to: "/" });
    }
  },
  component: AuditLogPage,
});

function AuditLogPage() {
  return (
    <PageContainer>
      <PageHeader
        title="Audit log"
        description="Sign-ins and configuration changes: who made them, when, and from where. Entries are kept for the number of days set on the Settings page."
      />
      <AuditLog />
    </PageContainer>
  );
}
