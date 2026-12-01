import { useQuery, useQueryClient } from "@tanstack/react-query";
import { useState } from "react";
import { Checkbox } from "@/components/ui/checkbox";
import { UPGRADE_COMMAND, type UpdateStatus, updateStatusQueryOptions } from "@/lib/updates";
import {
  generalError,
  SectionCard,
  type SectionFormProps,
  useSaveSection,
} from "./settings-section";

/**
 * Whether to check for new Eddymeter releases. Only admins see it: they
 * are the ones told about new releases.
 */
export function UpdateSettings({ data, canEdit, onSaved, submitLabel }: SectionFormProps) {
  const saved = data.settings.updates;
  const [check, setCheck] = useState(saved.check);
  const queryClient = useQueryClient();
  const status = useQuery({ ...updateStatusQueryOptions, enabled: canEdit });
  const mutation = useSaveSection("updates", (next) => {
    setCheck(next.settings.updates.check);
    // The notice follows the setting.
    void queryClient.invalidateQueries({ queryKey: updateStatusQueryOptions.queryKey });
    onSaved?.(next);
  });
  const dirty = check !== saved.check;

  return (
    <SectionCard
      title="Updates"
      description={
        <>
          Eddymeter never updates itself. To upgrade, run{" "}
          <code className="font-mono">{UPGRADE_COMMAND}</code> in the directory with its
          compose.yaml.
        </>
      }
      canEdit={canEdit}
      dirty={dirty}
      pending={mutation.isPending}
      saved={mutation.isSuccess}
      error={generalError(mutation.error)}
      submitLabel={submitLabel}
      onSubmit={() => mutation.mutate({ check })}
    >
      <div className="grid gap-1">
        <label
          htmlFor="updates-check"
          className="inline-flex cursor-pointer items-center gap-2 text-sm"
        >
          <Checkbox
            id="updates-check"
            name="updates-check"
            checked={check}
            onChange={(event) => setCheck(event.target.checked)}
          />
          Check for updates
        </label>
        <p className="text-sm text-muted-foreground">
          About once a day, the server asks GitHub for the latest release and tells admins when a
          newer one is out. The request names only the Eddymeter version. Turn this off to make no
          requests.
        </p>
      </div>
      {status.data && <UpdateStatusLine status={status.data} />}
    </SectionCard>
  );
}

function UpdateStatusLine({ status }: { status: UpdateStatus }) {
  const latest = status.latest_release;
  let detail: string;
  if (status.development_build) {
    detail = "This is a development build, so it isn't checked.";
  } else if (!status.enabled) {
    detail = "";
  } else if (status.update_available && latest) {
    detail = `Version ${latest.version} is available.`;
  } else if (status.checked_at) {
    detail = "It is up to date.";
  } else {
    detail = "It hasn't been checked yet.";
  }
  return (
    <p className="text-sm">
      This server runs version <span className="font-mono">{status.current_version}</span>.
      {detail && ` ${detail}`}
      {status.update_available && latest && (
        <>
          {" "}
          <a
            href={latest.url}
            target="_blank"
            rel="noreferrer"
            className="underline underline-offset-4"
          >
            Release notes
          </a>
        </>
      )}
    </p>
  );
}
