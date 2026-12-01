import { useQueryClient } from "@tanstack/react-query";
import { useState } from "react";
import { fieldError } from "@/lib/api";
import { parseWholeNumber } from "@/lib/settings";
import { storageQueryKey } from "@/lib/storage";
import {
  generalError,
  SectionCard,
  type SectionFormProps,
  SettingField,
  useSaveSection,
} from "./settings-section";
import { StorageCard } from "./storage-card";

interface RetentionSettingsProps extends SectionFormProps {
  /**
   * Whether to show the Storage card, with disk use and an estimate for
   * the retention being edited. It is for admins only.
   */
  showStorage?: boolean;
}

/**
 * How long raw flow records and hourly traffic totals are kept, optionally
 * with the disk space that needs.
 */
export function RetentionSettings({
  data,
  canEdit,
  onSaved,
  submitLabel,
  showStorage = false,
}: RetentionSettingsProps) {
  const saved = data.settings.retention;
  const {
    min_flow_retention_days: min,
    max_flow_retention_days: max,
    min_hourly_retention_days: minHourly,
    max_hourly_retention_days: maxHourly,
  } = data.limits;
  const [days, setDays] = useState(String(saved.flow_days));
  const [hourlyDays, setHourlyDays] = useState(String(saved.hourly_days));
  const [problem, setProblem] = useState<string | null>(null);
  const [hourlyProblem, setHourlyProblem] = useState<string | null>(null);
  const queryClient = useQueryClient();
  const mutation = useSaveSection("retention", (next) => {
    setDays(String(next.settings.retention.flow_days));
    setHourlyDays(String(next.settings.retention.hourly_days));
    // The storage warnings are for the saved retention.
    void queryClient.invalidateQueries({ queryKey: storageQueryKey });
    onSaved?.(next);
  });
  const dirty =
    days.trim() !== String(saved.flow_days) || hourlyDays.trim() !== String(saved.hourly_days);

  const liveDays = parseWholeNumber(days, min, max);
  const liveHourlyDays = parseWholeNumber(hourlyDays, minHourly, maxHourly);

  return (
    <>
      <SectionCard
        title="Data retention"
        description="Data older than this is deleted automatically. Flow records answer detailed questions about recent traffic; hourly totals keep longer history in far less space, and reports over long or old time ranges use them. Longer retention needs more disk space."
        canEdit={canEdit}
        dirty={dirty}
        pending={mutation.isPending}
        saved={mutation.isSuccess}
        error={generalError(mutation.error)}
        submitLabel={submitLabel}
        onSubmit={() => {
          const parsed = parseWholeNumber(days, min, max);
          const parsedHourly = parseWholeNumber(hourlyDays, minHourly, maxHourly);
          setProblem("error" in parsed ? parsed.error : null);
          setHourlyProblem("error" in parsedHourly ? parsedHourly.error : null);
          if ("error" in parsed || "error" in parsedHourly) {
            return;
          }
          if (parsedHourly.value < parsed.value) {
            setHourlyProblem("Keep hourly totals at least as long as flow records.");
            return;
          }
          mutation.mutate({ flow_days: parsed.value, hourly_days: parsedHourly.value });
        }}
      >
        <SettingField
          id="retention-flow-days"
          label="Keep flow records for (days)"
          type="number"
          inputMode="numeric"
          min={min}
          max={max}
          className="max-w-32"
          value={days}
          onChange={(event) => setDays(event.target.value)}
          error={problem ?? fieldError(mutation.error, "flow_days")}
          hint={`From ${min} to ${max} days. A shorter period deletes older records within a day or so of saving.`}
        />
        <SettingField
          id="retention-hourly-days"
          label="Keep hourly totals for (days)"
          type="number"
          inputMode="numeric"
          min={minHourly}
          max={maxHourly}
          className="max-w-32"
          value={hourlyDays}
          onChange={(event) => setHourlyDays(event.target.value)}
          error={hourlyProblem ?? fieldError(mutation.error, "hourly_days")}
          hint={`From ${minHourly.toLocaleString("en-US")} to ${maxHourly.toLocaleString("en-US")} days, and at least as long as flow records. Hourly totals are deleted a month at a time.`}
        />
      </SectionCard>
      {showStorage && (
        <StorageCard
          flowDays={"error" in liveDays ? null : liveDays.value}
          hourlyDays={"error" in liveHourlyDays ? null : liveHourlyDays.value}
        />
      )}
    </>
  );
}
