import { Link } from "@tanstack/react-router";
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

/** How long the audit log keeps entries. Only admins see it. */
export function AuditSettings({ data, canEdit, onSaved, submitLabel }: SectionFormProps) {
  const saved = data.settings.audit;
  const min = data.limits.min_audit_retention_days;
  const max = data.limits.max_audit_retention_days;
  const [days, setDays] = useState(String(saved.retention_days));
  const [problem, setProblem] = useState<string | null>(null);
  const mutation = useSaveSection("audit", (next) => {
    setDays(String(next.settings.audit.retention_days));
    onSaved?.(next);
  });
  const dirty = days.trim() !== String(saved.retention_days);

  return (
    <SectionCard
      title="Audit log"
      description={
        <>
          The{" "}
          <Link to="/audit-log" className="underline underline-offset-4">
            audit log
          </Link>{" "}
          records sign-ins and configuration changes: who made them, when, and from where. Older
          entries are deleted.
        </>
      }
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
        mutation.mutate({ retention_days: parsed.value });
      }}
    >
      <SettingField
        id="audit-retention-days"
        label="Keep audit log entries for (days)"
        type="number"
        inputMode="numeric"
        min={min}
        max={max}
        className="max-w-48"
        value={days}
        onChange={(event) => setDays(event.target.value)}
        error={problem ?? fieldError(mutation.error, "retention_days")}
        hint={`From ${min.toLocaleString("en-US")} to ${max.toLocaleString("en-US")} days. The default is 365.`}
      />
    </SectionCard>
  );
}
