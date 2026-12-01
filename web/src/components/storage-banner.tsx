import { useQuery } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";
import { HardDriveIcon } from "lucide-react";
import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert";
import { buttonVariants } from "@/components/ui/button";
import { storageQueryOptions, storageWarningText } from "@/lib/storage";

/**
 * Warns admins when the flow data the saved retention needs won't fit in
 * the free space on the ClickHouse disk, or when that disk is almost full.
 * Nothing is shown when the disk use can't be read.
 */
export function StorageBanner() {
  const query = useQuery(storageQueryOptions);
  const report = query.data;
  if (!report || report.warnings.length === 0) {
    return null;
  }
  return (
    <Alert className="mb-6 border-amber-500/50 text-amber-800 dark:text-amber-300">
      <HardDriveIcon />
      <AlertTitle>Flow data may run out of disk space.</AlertTitle>
      <AlertDescription>
        {report.warnings.map((w) => (
          <p key={w}>{storageWarningText(w, report)}</p>
        ))}
        <p>
          When the disk fills up, ClickHouse stops storing flows. Shorten the retention or add disk
          space.
        </p>
        <div className="mt-2">
          <Link to="/settings" hash="storage" className={buttonVariants({ size: "sm" })}>
            Review retention and storage
          </Link>
        </div>
      </AlertDescription>
    </Alert>
  );
}
