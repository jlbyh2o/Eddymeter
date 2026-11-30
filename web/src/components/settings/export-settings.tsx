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

/** The raw CSV export row cap. */
export function ExportSettings({ data, canEdit, onSaved, submitLabel }: SectionFormProps) {
  const saved = data.settings.export;
  const max = data.limits.max_raw_row_cap;
  const [rows, setRows] = useState(String(saved.raw_row_cap));
  const [problem, setProblem] = useState<string | null>(null);
  const mutation = useSaveSection("export", (next) => {
    setRows(String(next.settings.export.raw_row_cap));
    onSaved?.(next);
  });
  const dirty = rows.trim() !== String(saved.raw_row_cap);

  return (
    <SectionCard
      title="Export"
      description="Raw CSV exports contain individual flow records. They stop at this many rows, and say so, to keep files a manageable size."
      canEdit={canEdit}
      dirty={dirty}
      pending={mutation.isPending}
      saved={mutation.isSuccess}
      error={generalError(mutation.error)}
      submitLabel={submitLabel}
      onSubmit={() => {
        const parsed = parseWholeNumber(rows, 1, max);
        if ("error" in parsed) {
          setProblem(parsed.error);
          return;
        }
        setProblem(null);
        mutation.mutate({ raw_row_cap: parsed.value });
      }}
    >
      <SettingField
        id="export-raw-row-cap"
        label="Raw export row limit"
        type="number"
        inputMode="numeric"
        min={1}
        max={max}
        className="max-w-48"
        value={rows}
        onChange={(event) => setRows(event.target.value)}
        error={problem ?? fieldError(mutation.error, "raw_row_cap")}
        hint={`From 1 to ${max.toLocaleString("en-US")} rows.`}
      />
    </SectionCard>
  );
}
