import { cn } from "cn";
import { CheckIcon, CircleDashedIcon, TriangleAlertIcon } from "lucide-react";
import type * as React from "react";
import { Button } from "@/components/ui/button";
import { type StepId, stepIndex, stepStatus, stepTitle, wizardSteps } from "@/lib/setup-wizard";

/**
 * The list of wizard steps with the current one marked. On narrow screens
 * it collapses to "Step 3 of 8" and a progress bar.
 */
export function WizardProgress({ current, skipped }: { current: StepId; skipped: StepId[] }) {
  const position = stepIndex(current) + 1;
  const total = wizardSteps.length;
  return (
    <nav aria-label="Setup progress">
      <div className="space-y-2 md:hidden">
        <p className="text-sm text-muted-foreground">
          Step {position} of {total}: <span className="text-foreground">{stepTitle(current)}</span>
        </p>
        <div
          className="h-1.5 overflow-hidden rounded-full bg-muted"
          role="progressbar"
          aria-label="Setup progress"
          aria-valuemin={1}
          aria-valuemax={total}
          aria-valuenow={position}
          aria-valuetext={`Step ${position} of ${total}`}
        >
          <div className="h-full bg-primary" style={{ width: `${(position / total) * 100}%` }} />
        </div>
      </div>
      <ol className="hidden space-y-1 md:block">
        {wizardSteps.map((step, i) => {
          const status = stepStatus(step.id, current, skipped);
          return (
            <li
              key={step.id}
              aria-current={status === "current" ? "step" : undefined}
              className={cn(
                "flex items-center gap-3 rounded-md px-2 py-1.5 text-sm",
                status === "current" && "bg-muted font-medium text-foreground",
                status !== "current" && "text-muted-foreground",
              )}
            >
              <StepMarker status={status} number={i + 1} />
              <span>
                {step.title}
                {status === "complete" && <span className="sr-only"> (done)</span>}
                {status === "skipped" && <span className="sr-only"> (skipped)</span>}
              </span>
            </li>
          );
        })}
      </ol>
    </nav>
  );
}

function StepMarker({ status, number }: { status: ReturnType<typeof stepStatus>; number: number }) {
  const base = "flex size-6 shrink-0 items-center justify-center rounded-full text-xs";
  if (status === "complete") {
    return (
      <span className={cn(base, "bg-primary text-primary-foreground")} aria-hidden="true">
        <CheckIcon className="size-3.5" />
      </span>
    );
  }
  if (status === "skipped") {
    return (
      <span
        className={cn(base, "bg-amber-500/15 text-amber-700 dark:text-amber-400")}
        aria-hidden="true"
      >
        <TriangleAlertIcon className="size-3.5" />
      </span>
    );
  }
  return (
    <span
      className={cn(
        base,
        "border tabular-nums",
        status === "current" && "border-primary text-foreground",
      )}
      aria-hidden="true"
    >
      {number}
    </span>
  );
}

interface StepNavProps {
  onBack?: () => void;
  onNext?: () => void;
  nextLabel?: string;
  nextDisabled?: boolean;
  /** Says why Next is disabled, or what happens next. */
  note?: React.ReactNode;
  /** Offers to skip the step; the warning says what is missing until it is done. */
  skip?: { onSkip: () => void; warning: React.ReactNode };
  pending?: boolean;
}

/** The Back, Skip, and Next buttons at the bottom of each step. */
export function StepNav({
  onBack,
  onNext,
  nextLabel = "Next",
  nextDisabled,
  note,
  skip,
  pending,
}: StepNavProps) {
  return (
    <div className="space-y-3 border-t pt-4">
      {skip && (
        <div className="flex items-start gap-2 rounded-lg border border-amber-500/40 bg-amber-500/5 px-3 py-2 text-sm text-amber-800 dark:text-amber-300">
          <TriangleAlertIcon aria-hidden="true" className="mt-0.5 size-4 shrink-0" />
          <div>{skip.warning}</div>
        </div>
      )}
      {note && <div className="text-sm text-muted-foreground">{note}</div>}
      <div className="flex flex-wrap items-center gap-2">
        {onBack && (
          <Button type="button" variant="outline" onClick={onBack} disabled={pending}>
            Back
          </Button>
        )}
        <div className="ml-auto flex flex-wrap gap-2">
          {skip && (
            <Button type="button" variant="ghost" onClick={skip.onSkip} disabled={pending}>
              Skip for now
            </Button>
          )}
          {onNext && (
            <Button type="button" onClick={onNext} disabled={nextDisabled || pending}>
              {nextLabel}
            </Button>
          )}
        </div>
      </div>
    </div>
  );
}

/** A spinner icon for "waiting" states. */
export function Waiting({ children }: { children: React.ReactNode }) {
  return (
    <p role="status" className="flex items-center gap-2 text-sm text-muted-foreground">
      <CircleDashedIcon aria-hidden="true" className="size-4 animate-spin" />
      {children}
    </p>
  );
}
