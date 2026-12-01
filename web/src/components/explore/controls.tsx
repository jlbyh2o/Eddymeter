import { cn } from "cn";
import {
  AreaChartIcon,
  ChevronDownIcon,
  GitForkIcon,
  LineChartIcon,
  type LucideIcon,
  XIcon,
} from "lucide-react";
import { useId, useState } from "react";
import { Button } from "@/components/ui/button";
import {
  DropdownMenu,
  DropdownMenuCheckboxItem,
  DropdownMenuContent,
  DropdownMenuGroup,
  DropdownMenuLabel,
  DropdownMenuTrigger,
} from "@/components/ui/dropdown-menu";
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "@/components/ui/select";
import {
  CHART_TYPES,
  type ChartType,
  type ExploreView,
  type FieldCatalog,
  RANGE_PRESETS,
} from "@/lib/explore";
import { fromZonedInput, METRICS, type Metric, toZonedInput } from "@/lib/format";

/** The most group-by dimensions a report takes (internal/explore). */
const MAX_GROUP_BY = 4;

/**
 * The time range picker: presets, or a custom range entered as wall-clock
 * time in timeZone.
 */
export function TimeRangePicker({
  view,
  timeZone,
  onChange,
}: {
  view: ExploreView;
  timeZone: string;
  onChange: (patch: Partial<ExploreView>) => void;
}) {
  const fromId = useId();
  const toId = useId();
  const custom = Boolean(view.from && view.to);
  const [editing, setEditing] = useState(false);
  const now = Date.now();
  const [from, setFrom] = useState(() =>
    toZonedInput(view.from ? Date.parse(view.from) : now - 3_600_000, timeZone),
  );
  const [to, setTo] = useState(() => toZonedInput(view.to ? Date.parse(view.to) : now, timeZone));
  const fromMs = fromZonedInput(from, timeZone);
  const toMs = fromZonedInput(to, timeZone);
  const items = [
    ...RANGE_PRESETS.map((p) => ({ value: p.value, label: p.label })),
    { value: "custom", label: "Custom range…" },
  ];
  const valid = fromMs < toMs;

  return (
    <div className="flex flex-wrap items-center gap-2">
      <Select
        items={items}
        value={custom || editing ? "custom" : view.range}
        onValueChange={(v) => {
          if (v === "custom") {
            setEditing(true);
          } else if (v) {
            setEditing(false);
            onChange({ range: v, from: undefined, to: undefined });
          }
        }}
      >
        <SelectTrigger aria-label="Time range" className="w-44 bg-card shadow-2xs">
          <SelectValue />
        </SelectTrigger>
        <SelectContent>
          {items.map((i) => (
            <SelectItem key={i.value} value={i.value}>
              {i.label}
            </SelectItem>
          ))}
        </SelectContent>
      </Select>
      {(custom || editing) && (
        <>
          <label htmlFor={fromId} className="sr-only">
            From
          </label>
          <input
            id={fromId}
            type="datetime-local"
            className="h-8 rounded-lg border border-input bg-card px-2.5 text-sm outline-none focus-visible:border-ring focus-visible:ring-3 focus-visible:ring-ring/50 dark:bg-input/30"
            value={from}
            onChange={(e) => setFrom(e.target.value)}
          />
          <span className="text-sm text-muted-foreground">to</span>
          <label htmlFor={toId} className="sr-only">
            To
          </label>
          <input
            id={toId}
            type="datetime-local"
            className="h-8 rounded-lg border border-input bg-card px-2.5 text-sm outline-none focus-visible:border-ring focus-visible:ring-3 focus-visible:ring-ring/50 dark:bg-input/30"
            value={to}
            onChange={(e) => setTo(e.target.value)}
          />
          <Button
            size="sm"
            disabled={!valid}
            onClick={() => {
              setEditing(false);
              onChange({
                from: new Date(fromMs).toISOString(),
                to: new Date(toMs).toISOString(),
              });
            }}
          >
            Apply
          </Button>
        </>
      )}
    </div>
  );
}

/** Group-by: an ordered list of dimensions. */
export function GroupByPicker({
  catalog,
  value,
  onChange,
}: {
  catalog: FieldCatalog | undefined;
  value: string[];
  onChange: (groupBy: string[]) => void;
}) {
  const fields = (catalog?.fields ?? []).filter((f) => f.group_by);
  const label = (name: string) => fields.find((f) => f.name === name)?.label ?? name;
  return (
    <div className="flex flex-wrap items-center gap-1.5">
      <span className="text-xs font-medium tracking-wide text-muted-foreground uppercase">
        Group by
      </span>
      {value.map((g) => (
        <span
          key={g}
          className="inline-flex items-center gap-1 rounded-md border border-border/80 bg-muted/70 px-2 py-0.5 text-sm"
        >
          {label(g)}
          <button
            type="button"
            aria-label={`Stop grouping by ${label(g)}`}
            onClick={() => onChange(value.filter((x) => x !== g))}
          >
            <XIcon className="size-3.5 text-muted-foreground hover:text-foreground" />
          </button>
        </span>
      ))}
      {value.length === 0 && <span className="text-sm text-muted-foreground">nothing (total)</span>}
      <DropdownMenu>
        <DropdownMenuTrigger render={<Button variant="outline" size="sm" />}>
          {value.length === 0 ? "Choose" : "Change"}
          <ChevronDownIcon data-icon="inline-end" />
        </DropdownMenuTrigger>
        <DropdownMenuContent className="max-h-96 w-64 overflow-auto">
          <DropdownMenuGroup>
            <DropdownMenuLabel>Up to {MAX_GROUP_BY} dimensions</DropdownMenuLabel>
            {fields.map((f) => {
              const checked = value.includes(f.name);
              return (
                <DropdownMenuCheckboxItem
                  key={f.name}
                  checked={checked}
                  disabled={!checked && value.length >= MAX_GROUP_BY}
                  closeOnClick={false}
                  onCheckedChange={(on) =>
                    onChange(on ? [...value, f.name] : value.filter((x) => x !== f.name))
                  }
                >
                  {f.label}
                </DropdownMenuCheckboxItem>
              );
            })}
          </DropdownMenuGroup>
        </DropdownMenuContent>
      </DropdownMenu>
    </div>
  );
}

export function MetricPicker({
  value,
  onChange,
}: {
  value: Metric;
  onChange: (m: Metric) => void;
}) {
  return (
    <Select items={METRICS} value={value} onValueChange={(v) => v && onChange(v as Metric)}>
      <SelectTrigger aria-label="Metric" size="sm" className="w-38 bg-background/60">
        <SelectValue />
      </SelectTrigger>
      <SelectContent>
        {METRICS.map((m) => (
          <SelectItem key={m.value} value={m.value}>
            {m.label}
          </SelectItem>
        ))}
      </SelectContent>
    </Select>
  );
}

const LIMITS = [5, 10, 20, 50].map((n) => ({ value: String(n), label: `Top ${n}` }));

export function LimitPicker({ value, onChange }: { value: number; onChange: (n: number) => void }) {
  const items = LIMITS.some((l) => l.value === String(value))
    ? LIMITS
    : [...LIMITS, { value: String(value), label: `Top ${value}` }];
  return (
    <Select items={items} value={String(value)} onValueChange={(v) => v && onChange(Number(v))}>
      <SelectTrigger aria-label="Number of top groups" size="sm" className="w-24 bg-background/60">
        <SelectValue />
      </SelectTrigger>
      <SelectContent>
        {items.map((l) => (
          <SelectItem key={l.value} value={l.value}>
            {l.label}
          </SelectItem>
        ))}
      </SelectContent>
    </Select>
  );
}

const chartIcons: Record<ChartType, LucideIcon> = {
  area: AreaChartIcon,
  line: LineChartIcon,
  sankey: GitForkIcon,
};

/** A toggle for the chart type. */
export function ChartTypeToggle({
  value,
  onChange,
}: {
  value: ChartType;
  onChange: (c: ChartType) => void;
}) {
  return (
    <fieldset className="inline-flex items-center rounded-lg border bg-muted/50 p-0.5">
      <legend className="sr-only">Chart type</legend>
      {CHART_TYPES.map(({ value: c, label }) => {
        const Icon = chartIcons[c];
        const active = value === c;
        return (
          <button
            key={c}
            type="button"
            aria-pressed={active}
            className={cn(
              "inline-flex items-center gap-1.5 rounded-md px-2 py-0.5 text-xs font-medium transition-colors",
              active
                ? "bg-card text-foreground shadow-2xs"
                : "text-muted-foreground hover:text-foreground",
            )}
            onClick={() => onChange(c)}
          >
            <Icon className="size-3.5" aria-hidden="true" />
            {label}
          </button>
        );
      })}
    </fieldset>
  );
}
