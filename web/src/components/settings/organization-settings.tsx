import { useMemo, useState } from "react";
import { fieldError } from "@/lib/api";
import { browserTimeZone, listTimeZones } from "@/lib/settings";
import {
  generalError,
  SectionCard,
  type SectionFormProps,
  SettingField,
  useSaveSection,
} from "./settings-section";

/**
 * The organization's name and time zone. Until a time zone is saved, the
 * form suggests the browser's.
 */
export function OrganizationSettings({ data, canEdit, onSaved, submitLabel }: SectionFormProps) {
  const saved = data.settings.organization;
  const initialZone = saved.time_zone || (canEdit ? browserTimeZone() : "");
  const [name, setName] = useState(saved.name);
  const [timeZone, setTimeZone] = useState(initialZone);
  const zones = useMemo(() => listTimeZones(), []);
  const mutation = useSaveSection("organization", (next) => {
    setName(next.settings.organization.name);
    setTimeZone(next.settings.organization.time_zone);
    onSaved?.(next);
  });
  const dirty = name.trim() !== saved.name || timeZone.trim() !== saved.time_zone;

  return (
    <SectionCard
      title="Organization"
      description="The name of this install and the time zone reports use."
      canEdit={canEdit}
      dirty={dirty}
      pending={mutation.isPending}
      saved={mutation.isSuccess}
      error={generalError(mutation.error)}
      submitLabel={submitLabel}
      onSubmit={() => mutation.mutate({ name: name.trim(), time_zone: timeZone.trim() })}
    >
      <SettingField
        id="organization-name"
        label="Organization name"
        autoComplete="organization"
        maxLength={data.limits.max_organization_name}
        placeholder="Example Co"
        value={name}
        onChange={(event) => setName(event.target.value)}
        error={fieldError(mutation.error, "name")}
      />
      <SettingField
        id="organization-time-zone"
        label="Time zone"
        list="time-zones"
        autoComplete="off"
        spellCheck={false}
        placeholder={browserTimeZone()}
        value={timeZone}
        onChange={(event) => setTimeZone(event.target.value)}
        error={fieldError(mutation.error, "time_zone")}
        hint={
          saved.time_zone
            ? "Times are shown in this zone for everyone."
            : `Not set yet, so each person sees times in their browser's zone. Suggested from your browser (${browserTimeZone()}); saving sets it for everyone.`
        }
      />
      <datalist id="time-zones">
        {zones.map((zone) => (
          <option key={zone} value={zone} />
        ))}
      </datalist>
    </SectionCard>
  );
}
