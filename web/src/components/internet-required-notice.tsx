import { cn } from "cn";
import { WifiOff } from "lucide-react";
import type * as React from "react";

/**
 * Says that a feature needs internet access, which this server does not
 * have. The children explain what is missing.
 */
export function InternetRequiredNotice({
  className,
  children,
  ...props
}: React.ComponentProps<"div">) {
  return (
    <div
      role="status"
      className={cn(
        "flex items-start gap-2 rounded-lg border px-3 py-2 text-sm text-muted-foreground",
        className,
      )}
      {...props}
    >
      <WifiOff aria-hidden="true" className="mt-0.5 size-4 shrink-0" />
      <p>
        <span className="font-medium text-foreground">Requires internet access.</span> {children}
      </p>
    </div>
  );
}
