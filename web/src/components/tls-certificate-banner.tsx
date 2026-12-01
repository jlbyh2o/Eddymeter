import { useQuery } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";
import { TriangleAlertIcon } from "lucide-react";
import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert";
import { buttonVariants } from "@/components/ui/button";
import { formatDateTime, useTimeZone } from "@/lib/settings";
import { expiryWarning, tlsCertificateQueryOptions } from "@/lib/tls-certificate";

/**
 * Warns admins when the web interface's certificate expires within 30
 * days or has expired, with a link to replace it.
 */
export function TLSCertificateBanner() {
  const timeZone = useTimeZone();
  const query = useQuery({ ...tlsCertificateQueryOptions, refetchInterval: 60 * 60_000 });
  const info = query.data?.certificate;
  const message = info ? expiryWarning(info) : null;
  if (!info || !message) {
    return null;
  }

  return (
    <Alert className="mb-6 border-amber-500/50 text-amber-800 dark:text-amber-300">
      <TriangleAlertIcon />
      <AlertTitle>{message}</AlertTitle>
      <AlertDescription>
        <p>
          {info.expired ? "It expired on" : "It expires on"}{" "}
          {formatDateTime(info.not_after, timeZone)}.{" "}
          {info.expired
            ? "Browsers refuse it or warn about it."
            : "Upload a renewed certificate before then."}
        </p>
        <div className="mt-2">
          <Link to="/settings" hash="tls-certificate" className={buttonVariants({ size: "sm" })}>
            Replace the certificate
          </Link>
        </div>
      </AlertDescription>
    </Alert>
  );
}
