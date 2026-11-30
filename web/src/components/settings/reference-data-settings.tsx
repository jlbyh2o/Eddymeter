import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { RefreshCwIcon } from "lucide-react";
import { useState } from "react";
import { DbipAttribution } from "@/components/dbip-attribution";
import { errorText, FormError } from "@/components/form-error";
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
  checkReferenceData,
  formatDateTime,
  referenceDataQueryKey,
  useTimeZone,
} from "@/lib/settings";
import {
  FieldMessages,
  generalError,
  SectionCard,
  type SectionFormProps,
  useSaveSection,
} from "./settings-section";

const stateLabels: Record<ReferenceDataset["state"], string> = {
  pending: "Not checked yet",
  ok: "Up to date",
  offline: "No internet access",
  error: "Update failed",
};

/** How often the status is reloaded while the server checks for updates. */
const checkingPollMs = 2000;

/**
 * The AS and country data source, and the status of every reference
 * dataset with a button to look for updates now.
 */
export function ReferenceDataSettings({ data, canEdit, onSaved, submitLabel }: SectionFormProps) {
  const saved = data.settings.reference_data;
  const sources = data.limits.geo_sources;
  const [source, setSource] = useState(saved.geo_source);
  const mutation = useSaveSection("reference_data", (next) => {
    setSource(next.settings.reference_data.geo_source);
    onSaved?.(next);
  });
  const items = sources.map((s) => ({ value: s.id, label: s.name }));

  return (
    <SectionCard
      title="Reference data"
      description="AS numbers, countries, and service names come from public datasets that Flowalyzer downloads and keeps up to date. Without internet access, they show as unknown."
      canEdit={canEdit}
      dirty={source !== saved.geo_source}
      pending={mutation.isPending}
      saved={mutation.isSuccess}
      error={generalError(mutation.error)}
      submitLabel={submitLabel}
      onSubmit={() => mutation.mutate({ geo_source: source })}
    >
      <div className="grid gap-2">
        <Label htmlFor="reference-geo-source">AS and country source</Label>
        <Select
          items={items}
          value={source}
          onValueChange={(value) => value && setSource(value)}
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
          hint="DB-IP Lite is free, needs no account, and is updated monthly."
        />
      </div>
      <ReferenceDataStatus canCheck={canEdit} />
      <DbipAttribution />
    </SectionCard>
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
