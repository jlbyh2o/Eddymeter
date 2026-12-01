import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { CircleAlertIcon, CircleCheckIcon, RefreshCwIcon } from "lucide-react";
import type * as React from "react";
import { useState } from "react";
import { errorText, FormError } from "@/components/form-error";
import { ReferenceDataAttribution } from "@/components/geo-attribution";
import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Label } from "@/components/ui/label";
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "@/components/ui/select";
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from "@/components/ui/table";
import { fetchReferenceData, fieldError, type ReferenceDataset } from "@/lib/api";
import {
  type CredentialTest,
  checkReferenceData,
  formatDateTime,
  type ReferenceDataInput,
  referenceDataQueryKey,
  testReferenceDataCredentials,
  useTimeZone,
} from "@/lib/settings";
import {
  FieldMessages,
  generalError,
  SectionCard,
  type SectionFormProps,
  SettingField,
  useSaveSection,
} from "./settings-section";

const stateLabels: Record<ReferenceDataset["state"], string> = {
  pending: "Not checked yet",
  ok: "Up to date",
  offline: "No internet access",
  rejected: "Key rejected",
  error: "Update failed",
};

/** How often the status is reloaded while the server checks for updates. */
const checkingPollMs = 2000;

function ExternalLink({ href, children }: { href: string; children: React.ReactNode }) {
  return (
    <a
      href={href}
      target="_blank"
      rel="noopener noreferrer"
      className="underline underline-offset-4"
    >
      {children}
    </a>
  );
}

/** What each source is, shown under the source picker. */
const sourceHints: Record<string, React.ReactNode> = {
  "dbip-lite": "DB-IP Lite is free, needs no account, and is updated monthly.",
  "maxmind-geolite": (
    <>
      MaxMind GeoLite is free with a{" "}
      <ExternalLink href="https://www.maxmind.com/en/geolite2/signup">MaxMind account</ExternalLink>{" "}
      and is updated twice a week. Downloads come from download.maxmind.com, which redirects to a
      storage host this server must also be able to reach.
    </>
  ),
  "ipinfo-lite": (
    <>
      IPinfo Lite is free with an{" "}
      <ExternalLink href="https://ipinfo.io/signup">IPinfo account</ExternalLink> and is updated
      daily; Eddymeter downloads it once a week.
    </>
  ),
  "ip2location-lite": (
    <>
      IP2Location LITE is free with an{" "}
      <ExternalLink href="https://www.ip2location.com/register?id=lite">
        IP2Location LITE account
      </ExternalLink>{" "}
      and is updated on the 1st and 15th of each month; Eddymeter downloads each release once.
      Downloads come from www.ip2location.com, which redirects to a storage host this server must
      also be able to reach.
    </>
  ),
};

/**
 * Sources whose credentials can be tested. IP2Location counts every
 * request as a download, so its token is checked by the first download.
 */
const testable = new Set(["maxmind-geolite", "ipinfo-lite"]);

/**
 * The AS and country data source with its credentials, and the status of
 * every reference dataset with a button to look for updates now.
 */
export function ReferenceDataSettings({ data, canEdit, onSaved, submitLabel }: SectionFormProps) {
  const queryClient = useQueryClient();
  const saved = data.settings.reference_data;
  const sources = data.limits.geo_sources;
  const [source, setSource] = useState(saved.geo_source);
  const [accountId, setAccountId] = useState(saved.maxmind_account_id);
  const [licenseKey, setLicenseKey] = useState("");
  const [token, setToken] = useState("");
  const [ip2locationToken, setIP2LocationToken] = useState("");
  const input: ReferenceDataInput = {
    geo_source: source,
    maxmind_account_id: accountId,
    maxmind_license_key: licenseKey,
    ipinfo_token: token,
    ip2location_token: ip2locationToken,
  };
  const test = useMutation({ mutationFn: testReferenceDataCredentials });
  const mutation = useSaveSection("reference_data", (next) => {
    const r = next.settings.reference_data;
    setSource(r.geo_source);
    setAccountId(r.maxmind_account_id);
    setLicenseKey("");
    setToken("");
    setIP2LocationToken("");
    test.reset();
    // A changed source downloads at once; show its progress.
    void queryClient.invalidateQueries({ queryKey: referenceDataQueryKey });
    onSaved?.(next);
  });
  const items = sources.map((s) => ({ value: s.id, label: s.name }));
  // Saving another source deletes the saved credentials of this one.
  const dropped =
    source === saved.geo_source
      ? null
      : saved.geo_source === "maxmind-geolite" && saved.maxmind_license_key_set
        ? "Saving deletes the saved MaxMind account ID and license key."
        : saved.geo_source === "ipinfo-lite" && saved.ipinfo_token_set
          ? "Saving deletes the saved IPinfo token."
          : saved.geo_source === "ip2location-lite" && saved.ip2location_token_set
            ? "Saving deletes the saved IP2Location token."
            : null;
  const dirty =
    source !== saved.geo_source ||
    accountId !== saved.maxmind_account_id ||
    licenseKey !== "" ||
    token !== "" ||
    ip2locationToken !== "";
  // The save's errors, or else the test's, for each field.
  const fieldMessage = (field: string) =>
    fieldError(mutation.error, field) ?? fieldError(test.error, field);
  const edit = (set: (value: string) => void) => (value: string) => {
    set(value);
    test.reset();
  };

  return (
    <SectionCard
      title="Reference data"
      description="AS numbers, countries, and service names come from public datasets that Eddymeter downloads and keeps up to date. Without internet access, they show as unknown."
      canEdit={canEdit}
      dirty={dirty}
      pending={mutation.isPending}
      saved={mutation.isSuccess}
      error={generalError(mutation.error)}
      submitLabel={submitLabel}
      onSubmit={() => mutation.mutate(input)}
    >
      <div className="grid gap-2">
        <Label htmlFor="reference-geo-source">AS and country source</Label>
        <Select
          items={items}
          value={source}
          onValueChange={(value) => value && edit(setSource)(value)}
          disabled={!canEdit}
        >
          <SelectTrigger id="reference-geo-source" className="w-full max-w-sm">
            <SelectValue />
          </SelectTrigger>
          <SelectContent>
            {items.map((item) => (
              <SelectItem key={item.value} value={item.value}>
                {item.label}
              </SelectItem>
            ))}
          </SelectContent>
        </Select>
        <FieldMessages
          id="reference-geo-source"
          error={fieldError(mutation.error, "geo_source")}
          hint={
            <>
              {sourceHints[source]}
              {dropped && <p className="mt-1">{dropped}</p>}
            </>
          }
        />
      </div>
      {source === "maxmind-geolite" && (
        <div className="grid max-w-sm gap-4">
          <SettingField
            id="reference-maxmind-account-id"
            label="MaxMind account ID"
            value={accountId}
            inputMode="numeric"
            autoComplete="off"
            onChange={(e) => edit(setAccountId)(e.target.value)}
            error={fieldMessage("maxmind_account_id")}
          />
          <SettingField
            id="reference-maxmind-license-key"
            label="License key"
            type="password"
            autoComplete="new-password"
            value={licenseKey}
            placeholder={saved.maxmind_license_key_set ? "••••••••" : ""}
            onChange={(e) => edit(setLicenseKey)(e.target.value)}
            error={fieldMessage("maxmind_license_key")}
            hint={
              saved.maxmind_license_key_set
                ? "Leave blank to keep the saved key."
                : "Create one under Manage license keys in your MaxMind account."
            }
          />
        </div>
      )}
      {source === "ipinfo-lite" && (
        <div className="grid max-w-sm gap-4">
          <SettingField
            id="reference-ipinfo-token"
            label="Access token"
            type="password"
            autoComplete="new-password"
            value={token}
            placeholder={saved.ipinfo_token_set ? "••••••••" : ""}
            onChange={(e) => edit(setToken)(e.target.value)}
            error={fieldMessage("ipinfo_token")}
            hint={
              saved.ipinfo_token_set
                ? "Leave blank to keep the saved token."
                : "Shown on the Token page of your IPinfo account."
            }
          />
        </div>
      )}
      {source === "ip2location-lite" && (
        <div className="grid max-w-sm gap-4">
          <SettingField
            id="reference-ip2location-token"
            label="Download token"
            type="password"
            autoComplete="new-password"
            value={ip2locationToken}
            placeholder={saved.ip2location_token_set ? "••••••••" : ""}
            onChange={(e) => edit(setIP2LocationToken)(e.target.value)}
            error={fieldMessage("ip2location_token")}
            hint={
              saved.ip2location_token_set
                ? "Leave blank to keep the saved token."
                : "Shown in your IP2Location LITE account."
            }
          />
          {canEdit && (
            <p className="text-sm text-muted-foreground">
              IP2Location counts every request as a download, so the token can't be tested here. It
              is checked when the data downloads after you save; the status below shows the result.
            </p>
          )}
        </div>
      )}
      {canEdit && testable.has(source) && (
        <CredentialTestResult
          pending={test.isPending}
          result={test.data}
          error={generalError(test.error)}
          onTest={() => test.mutate(input)}
        />
      )}
      <ReferenceDataStatus canCheck={canEdit} />
      <ReferenceDataAttribution />
    </SectionCard>
  );
}

/** A "Test credentials" button and the outcome of the last test. */
function CredentialTestResult({
  pending,
  result,
  error,
  onTest,
}: {
  pending: boolean;
  result?: CredentialTest;
  error: string | null;
  onTest: () => void;
}) {
  return (
    <div className="grid gap-2">
      <div>
        <Button type="button" variant="outline" size="sm" disabled={pending} onClick={onTest}>
          {pending ? "Testing…" : "Test credentials"}
        </Button>
      </div>
      <div aria-live="polite">
        {!pending && result?.ok && (
          <p className="flex items-center gap-2 text-sm">
            <CircleCheckIcon
              aria-hidden="true"
              className="size-4 text-emerald-600 dark:text-emerald-400"
            />
            The credentials work. Save to start using this source.
          </p>
        )}
        {!pending && result && !result.ok && (
          <Alert variant="destructive">
            <CircleAlertIcon />
            <AlertTitle>
              {result.rejected ? "The credentials were rejected" : "The test failed"}
            </AlertTitle>
            <AlertDescription>{result.message}</AlertDescription>
          </Alert>
        )}
        {!pending && <FormError message={error} />}
      </div>
    </div>
  );
}

/** A table of the reference datasets, with a "Check for updates now" button. */
export function ReferenceDataStatus({ canCheck }: { canCheck: boolean }) {
  const queryClient = useQueryClient();
  const timeZone = useTimeZone();
  const status = useQuery({
    queryKey: referenceDataQueryKey,
    queryFn: ({ signal }) => fetchReferenceData(signal),
    refetchInterval: (query) => (query.state.data?.checking ? checkingPollMs : false),
  });
  const check = useMutation({
    mutationFn: checkReferenceData,
    onSuccess: (next) => queryClient.setQueryData(referenceDataQueryKey, next),
  });
  const checking = check.isPending || status.data?.checking === true;
  const when = (iso?: string) => (iso ? formatDateTime(iso, timeZone) : "—");

  return (
    <div className="grid gap-2">
      <div className="flex flex-wrap items-center justify-between gap-2">
        <h3 className="text-sm font-medium">Datasets</h3>
        {canCheck && (
          <Button
            type="button"
            variant="outline"
            size="sm"
            disabled={checking}
            onClick={() => check.mutate()}
          >
            <RefreshCwIcon data-icon="inline-start" className={checking ? "animate-spin" : ""} />
            {checking ? "Checking…" : "Check for updates now"}
          </Button>
        )}
      </div>
      <FormError message={errorText(check.error) ?? errorText(status.error)} />
      <Table>
        <TableHeader>
          <TableRow>
            <TableHead>Dataset</TableHead>
            <TableHead>Version</TableHead>
            <TableHead>Status</TableHead>
            <TableHead>Last updated</TableHead>
            <TableHead>Last checked</TableHead>
          </TableRow>
        </TableHeader>
        <TableBody>
          {status.data?.datasets.map((d) => (
            <TableRow key={d.name}>
              <TableCell className="whitespace-normal">
                <div className="font-medium">{d.description}</div>
                <div className="text-muted-foreground">{d.source}</div>
              </TableCell>
              <TableCell className="font-mono">{d.version || "—"}</TableCell>
              <TableCell className="whitespace-normal">
                <Badge
                  variant={
                    d.state === "ok"
                      ? "secondary"
                      : d.state === "pending"
                        ? "outline"
                        : "destructive"
                  }
                >
                  {stateLabels[d.state]}
                </Badge>
                {!d.loaded && <div className="text-muted-foreground">Not loaded</div>}
                {d.message && (
                  <div className="max-w-xs break-words text-xs text-muted-foreground">
                    {d.message}
                  </div>
                )}
              </TableCell>
              <TableCell>{when(d.updatedAt)}</TableCell>
              <TableCell>{when(d.checkedAt)}</TableCell>
            </TableRow>
          ))}
        </TableBody>
      </Table>
      <p className="text-xs text-muted-foreground">Times are in {timeZone}.</p>
    </div>
  );
}
