import { cn } from "cn";
import { CheckIcon } from "lucide-react";
import type * as React from "react";

interface CheckboxProps extends Omit<React.ComponentProps<"input">, "type"> {}

/** A styled checkbox built on a native input so labels, forms, and ARIA work natively. */
export function Checkbox({ className, ...props }: CheckboxProps) {
  return (
    <span
      className={cn("relative inline-flex size-4 shrink-0 items-center justify-center", className)}
    >
      <input
        type="checkbox"
        className="peer size-4 cursor-pointer appearance-none rounded-[4px] border border-input bg-card transition-colors checked:border-primary checked:bg-primary focus-visible:border-ring focus-visible:ring-3 focus-visible:ring-ring/50 disabled:cursor-not-allowed disabled:opacity-50 dark:bg-input/30 dark:checked:bg-primary"
        {...props}
      />
      <CheckIcon
        aria-hidden="true"
        className="pointer-events-none absolute size-3 stroke-[2.75] text-primary-foreground opacity-0 transition-opacity peer-checked:opacity-100"
      />
    </span>
  );
}
