import { cn } from "cn";

/** The Eddymeter geometric flow/eddy mark. */
export function BrandMark({ className }: { className?: string }) {
  return (
    <span
      className={cn(
        "inline-flex size-7 shrink-0 items-center justify-center rounded-lg bg-primary text-primary-foreground shadow-xs",
        className,
      )}
      aria-hidden="true"
    >
      <svg viewBox="0 0 24 24" fill="none" className="size-4.5" aria-hidden="true">
        <path
          d="M4.5 10.2C6.8 6.4 10.8 5.2 14.6 6.6C18.1 7.9 19.9 11.3 18.8 14.8C17.8 17.9 14.5 19.5 11.2 18.7C8.4 18 6.8 15.4 7.5 12.8C8.1 10.7 10.2 9.6 12.2 10.2C13.8 10.6 14.7 12.2 14.2 13.7C13.8 14.9 12.6 15.5 11.4 15.2"
          stroke="currentColor"
          strokeWidth="2.1"
          strokeLinecap="round"
        />
        <circle cx="11.4" cy="13.2" r="1.35" fill="currentColor" />
      </svg>
    </span>
  );
}
