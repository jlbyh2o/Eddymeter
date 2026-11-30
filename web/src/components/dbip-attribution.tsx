import { cn } from "cn";
import type * as React from "react";

/**
 * Credits DB-IP for the AS and country data. DB-IP Lite is licensed under
 * CC BY 4.0, which requires this link on pages that show its results.
 */
export function DbipAttribution({ className, ...props }: React.ComponentProps<"p">) {
  return (
    <p className={cn("text-xs text-muted-foreground", className)} {...props}>
      <a
        href="https://db-ip.com"
        target="_blank"
        rel="noopener noreferrer"
        className="underline-offset-4 hover:underline"
      >
        IP Geolocation by DB-IP
      </a>
    </p>
  );
}
