import { createFileRoute, redirect } from "@tanstack/react-router";
import { AuditLog } from "@/components/audit-log";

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
    <div className="space-y-6">
      <div>
        <h1 className="text-2xl font-semibold tracking-tight">Audit log</h1>
        <p className="text-muted-foreground">
          Sign-ins and configuration changes: who made them, when, and from where. Entries are kept
          for the number of days set on the Settings page.
        </p>
      </div>
      <AuditLog />
    </div>
  );
}
