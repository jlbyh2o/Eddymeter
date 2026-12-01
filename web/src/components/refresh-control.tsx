import { cn } from "cn";
import { PauseIcon, PlayIcon, RefreshCwIcon } from "lucide-react";
import { useEffect } from "react";
import { Button } from "@/components/ui/button";
import { ignoreShortcut } from "@/lib/shortcuts";

/**
 * Manual refresh button with an optional auto-refresh toggle and 'r' hotkey.
 */
export function RefreshControl({
  fetching,
  autoRefresh,
  onRefresh,
  onToggleAutoRefresh,
  showAutoToggle = true,
}: {
  fetching: boolean;
  autoRefresh: boolean;
  onRefresh: () => void;
  onToggleAutoRefresh?: () => void;
  showAutoToggle?: boolean;
}) {
  useEffect(() => {
    const onKeyDown = (event: KeyboardEvent) => {
      if (ignoreShortcut(event)) {
        return;
      }
      if (event.key.toLowerCase() === "r") {
        event.preventDefault();
        onRefresh();
      }
    };
    window.addEventListener("keydown", onKeyDown);
    return () => window.removeEventListener("keydown", onKeyDown);
  }, [onRefresh]);

  return (
    <div className="inline-flex items-center rounded-lg border bg-card p-0.5 shadow-2xs">
      <Button
        type="button"
        variant="ghost"
        size="sm"
        onClick={onRefresh}
        aria-label="Refresh data"
        title="Refresh now (R)"
        className="h-7 gap-1.5 rounded-md px-2 text-xs text-muted-foreground hover:text-foreground"
      >
        <RefreshCwIcon className={cn("size-3.5", fetching && "animate-spin text-primary")} />
        <span className="hidden sm:inline">Refresh</span>
      </Button>
      {showAutoToggle && onToggleAutoRefresh && (
        <Button
          type="button"
          variant="ghost"
          size="sm"
          aria-pressed={autoRefresh}
          aria-label={autoRefresh ? "Pause auto-refresh" : "Resume auto-refresh"}
          title={autoRefresh ? "Auto-refreshing every 60s (click to pause)" : "Auto-refresh paused"}
          onClick={onToggleAutoRefresh}
          className={cn(
            "h-7 gap-1.5 rounded-md px-2 text-xs",
            autoRefresh
              ? "text-foreground hover:bg-muted"
              : "text-muted-foreground hover:text-foreground",
          )}
        >
          {autoRefresh ? (
            <>
              <span className="size-1.5 rounded-full bg-success" aria-hidden="true" />
              <span className="hidden md:inline">Live</span>
              <PauseIcon className="size-3 text-muted-foreground md:hidden" />
            </>
          ) : (
            <>
              <PlayIcon className="size-3" />
              <span className="hidden md:inline">Paused</span>
            </>
          )}
        </Button>
      )}
    </div>
  );
}
