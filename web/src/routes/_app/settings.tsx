import { useQuery } from "@tanstack/react-query";
import { createFileRoute } from "@tanstack/react-router";
import { errorText, FormError } from "@/components/form-error";
import { AuditSettings } from "@/components/settings/audit-settings";
import { BackupSettings } from "@/components/settings/backup-settings";
import { CollectionSettings, WebInterfaceInfo } from "@/components/settings/collection-settings";
import { ExportSettings } from "@/components/settings/export-settings";
import { OrganizationSettings } from "@/components/settings/organization-settings";
import { ReferenceDataSettings } from "@/components/settings/reference-data-settings";
import { RetentionSettings } from "@/components/settings/retention-settings";
import { TLSCertificateSettings } from "@/components/settings/tls-certificate-settings";
import { UpdateSettings } from "@/components/settings/update-settings";
import { settingsQueryOptions } from "@/lib/settings";

export const Route = createFileRoute("/_app/settings")({
  loader: ({ context }) => context.queryClient.ensureQueryData(settingsQueryOptions),
  component: SettingsPage,
});

function SettingsPage() {
  const { user } = Route.useRouteContext();
  const canEdit = user.role === "admin";
  const settings = useQuery(settingsQueryOptions);
  const data = settings.data;

  return (
    <div className="max-w-3xl space-y-6">
      <div>
        <h1 className="text-2xl font-semibold tracking-tight">Settings</h1>
        <p className="text-muted-foreground">
          {canEdit
            ? "Changes take effect as soon as you save them."
            : "Only admins can change settings."}
        </p>
      </div>
      <FormError message={errorText(settings.error)} />
      {data && (
        <>
          <OrganizationSettings data={data} canEdit={canEdit} />
          <RetentionSettings data={data} canEdit={canEdit} showStorage={canEdit} />
          <CollectionSettings data={data} canEdit={canEdit} />
          <WebInterfaceInfo data={data} />
          <TLSCertificateSettings canEdit={canEdit} />
          <ReferenceDataSettings data={data} canEdit={canEdit} />
          <ExportSettings data={data} canEdit={canEdit} />
          {canEdit && <AuditSettings data={data} canEdit={canEdit} />}
          {canEdit && <UpdateSettings data={data} canEdit={canEdit} />}
          {canEdit && <BackupSettings />}
        </>
      )}
    </div>
  );
}
