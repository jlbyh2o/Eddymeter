import { useQuery } from "@tanstack/react-query";
import { createFileRoute, useLocation } from "@tanstack/react-router";
import { cn } from "cn";
import {
  ArchiveIcon,
  Building2Icon,
  DatabaseIcon,
  GlobeIcon,
  type LucideIcon,
  ShieldCheckIcon,
} from "lucide-react";
import { useEffect, useState } from "react";
import { errorText, FormError } from "@/components/form-error";
import { PageContainer, PageHeader } from "@/components/page-layout";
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

type SectionId = "general" | "collection" | "network" | "data" | "backup";

interface SectionDef {
  id: SectionId;
  label: string;
  description: string;
  icon: LucideIcon;
  adminOnly?: boolean;
}

const sections: SectionDef[] = [
  {
    id: "general",
    label: "General",
    description: "Organization name, time zone, and updates",
    icon: Building2Icon,
  },
  {
    id: "collection",
    label: "Collection & storage",
    description: "Flow ports, retention, and disk estimates",
    icon: DatabaseIcon,
  },
  {
    id: "network",
    label: "Network & TLS",
    description: "Web interface address and certificates",
    icon: ShieldCheckIcon,
  },
  {
    id: "data",
    label: "Data & exports",
    description: "AS/country lookups, CSV caps, and audit log",
    icon: GlobeIcon,
  },
  {
    id: "backup",
    label: "Backup & restore",
    description: "Encrypted configuration backups",
    icon: ArchiveIcon,
    adminOnly: true,
  },
];

function sectionForHash(hash: string): SectionId | null {
  switch (hash.replace(/^#/, "")) {
    case "storage":
      return "collection";
    case "tls-certificate":
      return "network";
    case "backup":
      return "backup";
    default:
      return null;
  }
}

function SettingsPage() {
  const { user } = Route.useRouteContext();
  const canEdit = user.role === "admin";
  const settings = useQuery(settingsQueryOptions);
  const data = settings.data;
  const visibleSections = sections.filter((s) => !s.adminOnly || canEdit);

  // Banners link to sections by hash (/settings#storage, #tls-certificate).
  // The router changes the hash without a hashchange event, so follow its
  // location instead.
  const hash = useLocation({ select: (location) => location.hash });
  const hashSection = sectionForHash(hash);
  const linked = hashSection && (canEdit || hashSection !== "backup") ? hashSection : null;
  const [active, setActive] = useState<SectionId>(linked ?? "general");
  const loaded = data !== undefined;

  useEffect(() => {
    if (!linked) {
      return;
    }
    setActive(linked);
    if (loaded) {
      requestAnimationFrame(() => {
        document
          .getElementById(hash.replace(/^#/, ""))
          ?.scrollIntoView({ behavior: "smooth", block: "start" });
      });
    }
  }, [linked, hash, loaded]);

  return (
    <PageContainer width="narrow">
      <PageHeader
        title="Settings"
        description={
          canEdit
            ? "Changes take effect as soon as you save them."
            : "Only admins can change settings."
        }
      />
      <FormError message={errorText(settings.error)} />

      {data && (
        <div className="grid items-start gap-6 md:grid-cols-[13.5rem_minmax(0,1fr)]">
          <nav
            aria-label="Settings sections"
            className="flex gap-1 overflow-x-auto pb-1 md:sticky md:top-6 md:flex-col md:overflow-visible md:pb-0"
          >
            {visibleSections.map((section) => {
              const Icon = section.icon;
              const isCurrent = active === section.id;
              return (
                <button
                  key={section.id}
                  type="button"
                  aria-current={isCurrent ? "page" : undefined}
                  title={section.description}
                  onClick={() => setActive(section.id)}
                  className={cn(
                    "flex shrink-0 items-center gap-2.5 rounded-lg px-3 py-2 text-left text-sm transition-colors",
                    isCurrent
                      ? "bg-card font-medium text-foreground shadow-2xs ring-1 ring-border"
                      : "text-muted-foreground hover:bg-muted/70 hover:text-foreground",
                  )}
                >
                  <Icon
                    className={cn("size-4 shrink-0", isCurrent && "text-primary")}
                    aria-hidden="true"
                  />
                  <span>{section.label}</span>
                </button>
              );
            })}
          </nav>

          <div className="min-w-0 space-y-6">
            {active === "general" && (
              <>
                <OrganizationSettings data={data} canEdit={canEdit} />
                {canEdit && <UpdateSettings data={data} canEdit={canEdit} />}
              </>
            )}
            {active === "collection" && (
              <>
                <CollectionSettings data={data} canEdit={canEdit} />
                <RetentionSettings data={data} canEdit={canEdit} showStorage={canEdit} />
              </>
            )}
            {active === "network" && (
              <>
                <WebInterfaceInfo data={data} />
                <TLSCertificateSettings canEdit={canEdit} />
              </>
            )}
            {active === "data" && (
              <>
                <ReferenceDataSettings data={data} canEdit={canEdit} />
                <ExportSettings data={data} canEdit={canEdit} />
                {canEdit && <AuditSettings data={data} canEdit={canEdit} />}
              </>
            )}
            {active === "backup" && canEdit && <BackupSettings />}
          </div>
        </div>
      )}
    </PageContainer>
  );
}
