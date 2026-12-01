import { useQuery } from "@tanstack/react-query";
import { ExternalLinkIcon, SparklesIcon, XIcon } from "lucide-react";
import { useState } from "react";
import { CommandBlock } from "@/components/command-block";
import { Alert, AlertAction, AlertDescription, AlertTitle } from "@/components/ui/alert";
import { Button } from "@/components/ui/button";
import type { User } from "@/lib/auth";
import {
  dismissUpdate,
  isUpdateDismissed,
  UPGRADE_COMMAND,
  updateStatusQueryOptions,
} from "@/lib/updates";

/**
 * Tells admins that a newer Eddymeter release is out and how to upgrade.
 * Dismissing it hides it in this browser until the next release. Viewers
 * see nothing, and nothing is shown when the check fails or is off.
 */
export function UpdateNotice({ user }: { user: User }) {
  const isAdmin = user.role === "admin";
  const status = useQuery({ ...updateStatusQueryOptions, enabled: isAdmin });
  const [dismissed, setDismissed] = useState<string | null>(null);
  const release = status.data?.latest_release;
  if (
    !isAdmin ||
    !status.data?.update_available ||
    !release ||
    dismissed === release.version ||
    isUpdateDismissed(release.version)
  ) {
    return null;
  }
  return (
    <Alert variant="info" className="mb-4" role="region" aria-label="Update available">
      <SparklesIcon />
      <AlertTitle>
        Eddymeter {release.version} is available (you have {status.data.current_version})
      </AlertTitle>
      <AlertDescription>
        <a
          href={release.url}
          target="_blank"
          rel="noreferrer"
          className="inline-flex items-center gap-1 underline underline-offset-4"
        >
          Release notes
          <ExternalLinkIcon className="size-3.5" />
        </a>
        <div className="w-full max-w-xl text-foreground">
          <CommandBlock
            title="Upgrade"
            description={`Run this in the directory with Eddymeter's compose.yaml. If its .env file pins EDDYMETER_VERSION, set it to ${release.version} first. Database changes are applied automatically when it starts.`}
            code={UPGRADE_COMMAND}
          />
        </div>
      </AlertDescription>
      <AlertAction>
        <Button
          type="button"
          variant="ghost"
          size="icon-sm"
          aria-label="Dismiss"
          onClick={() => {
            dismissUpdate(release.version);
            setDismissed(release.version);
          }}
        >
          <XIcon />
        </Button>
      </AlertAction>
    </Alert>
  );
}
