import { useState } from "react";
import { fieldError } from "@/lib/api";
import { parseWholeNumber } from "@/lib/settings";
import {
  generalError,
  SectionCard,
  type SectionFormProps,
  SettingField,
  useSaveSection,
} from "./settings-section";

/** How long raw flow records are kept. */
export function RetentionSettings({ data, canEdit, onSaved, submitLabel }: SectionFormProps) {
  const saved = data.settings.retention;
  const { min_flow_retention_days: min, max_flow_retention_days: max } = data.limits;
  const [days, setDays] = useState(String(saved.flow_days));
  const [problem, setProblem] = useState<string | null>(null);
  const mutation = useSaveSection("retention", (next) => {
    setDays(String(next.settings.retention.flow_days));
    onSaved?.(next);
  });
  const dirty = days.trim() !== String(saved.flow_days);

  return (
    <SectionCard
      title="Data retention"
      description="Flow records older than this are deleted automatically, a whole day at a time. Longer retention needs more disk space."
      canEdit={canEdit}
      dirty={dirty}
      pending={mutation.isPending}
      saved={mutation.isSuccess}
      error={generalError(mutation.error)}
      submitLabel={submitLabel}
      onSubmit={() => {
        const parsed = parseWholeNumber(days, min, max);
        if ("error" in parsed) {
          setProblem(parsed.error);
          return;
        }
        setProblem(null);
        mutation.mutate({ flow_days: parsed.value });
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
    </SectionCard>
  );
}
