import { cn } from "cn";
import type * as React from "react";

// Data pages use the full width of the window so tables and charts grow
// with it; forms and long text keep a readable width.
const widthClasses = {
  full: "w-full",
  narrow: "mx-auto w-full max-w-5xl",
} as const;

/** Sizes and spaces a signed-in page consistently across viewports. */
export function PageContainer({
  width = "full",
  className,
  children,
}: {
  width?: keyof typeof widthClasses;
  className?: string;
  children: React.ReactNode;
}) {
  return <div className={cn(widthClasses[width], "space-y-6", className)}>{children}</div>;
}

/** Shared page title, description, optional eyebrow, and right-aligned actions. */
export function PageHeader({
  eyebrow,
  title,
  description,
  actions,
  className,
}: {
  eyebrow?: React.ReactNode;
  title: React.ReactNode;
  description?: React.ReactNode;
  actions?: React.ReactNode;
  className?: string;
}) {
  return (
    <div className={cn("space-y-2", className)}>
      {eyebrow}
      <div className="flex flex-wrap items-start justify-between gap-3">
        <div className="min-w-0 space-y-1">
          <h1 className="text-2xl font-semibold tracking-tight">{title}</h1>
          {description && <p className="max-w-3xl text-sm text-muted-foreground">{description}</p>}
        </div>
        {actions && <div className="flex flex-wrap items-center gap-2">{actions}</div>}
      </div>
    </div>
  );
}

/** A clean card surface wrapper for data tables with subtle header shading. */
export function TableCard({
  className,
  children,
}: {
  className?: string;
  children: React.ReactNode;
}) {
  return (
    <div
      className={cn(
        "overflow-hidden rounded-xl bg-card text-card-foreground ring-1 ring-foreground/10 [&_thead]:bg-muted/40 [&_th]:px-4 [&_td]:px-4",
        className,
      )}
    >
      {children}
    </div>
  );
}
