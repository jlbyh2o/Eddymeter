import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";
import { TriangleAlertIcon } from "lucide-react";
import { errorText } from "@/components/form-error";
import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert";
import { Button, buttonVariants } from "@/components/ui/button";
import {
  saveSetupProgress,
  setupProgressQueryKey,
  setupProgressQueryOptions,
  unfinishedSetupMessage,
} from "@/lib/setup-wizard";

/**
 * Reminds admins of setup steps they skipped, with a link back to the
 * wizard. Dismissing it forgets the skipped steps.
 */
export function SetupBanner() {
  const queryClient = useQueryClient();
  const progress = useQuery(setupProgressQueryOptions);
  const dismiss = useMutation({
    mutationFn: () => saveSetupProgress("done", []),
    onSuccess: (next) => queryClient.setQueryData(setupProgressQueryKey, next),
  });
  const data = progress.data;
  const message = data?.completed ? unfinishedSetupMessage(data.skipped) : null;
  if (!data || !message) {
    return null;
  }

  return (
    <Alert className="mb-6 border-amber-500/50 text-amber-800 dark:text-amber-300">
      <TriangleAlertIcon />
      <AlertTitle>{message}</AlertTitle>
      <AlertDescription>
        <p>
          Flowalyzer needs a device sending flows, with a role on each of its interfaces, to show
          correct totals.
        </p>
        {dismiss.error && <p className="text-destructive">{errorText(dismiss.error)}</p>}
        <div className="mt-2 flex flex-wrap gap-2">
          <Link
            to="/setup"
            search={{ step: data.skipped[0] }}
            className={buttonVariants({ size: "sm" })}
          >
            Finish setup
          </Link>
          <Button
            size="sm"
            variant="outline"
            disabled={dismiss.isPending}
            onClick={() => dismiss.mutate()}
          >
            Dismiss
          </Button>
        </div>
      </AlertDescription>
    </Alert>
  );
}
