import { ChevronDownIcon, XIcon } from "lucide-react";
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
import { type ChartType, type ExploreView, type FieldCatalog, RANGE_PRESETS } from "@/lib/explore";
import { METRICS, type Metric } from "@/lib/format";

/** The most group-by dimensions a report takes (internal/explore). */
const MAX_GROUP_BY = 4;

/** Formats a Date for a datetime-local input, in the browser's time zone. */
export function toLocalInput(d: Date): string {
  const pad = (n: number) => String(n).padStart(2, "0");
  return `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())}T${pad(d.getHours())}:${pad(d.getMinutes())}`;
}

/** The time range picker: presets, or a custom range in local time. */
export function TimeRangePicker({
  view,
  onChange,
}: {
  view: ExploreView;
  onChange: (patch: Partial<ExploreView>) => void;
}) {
  const fromId = useId();
  const toId = useId();
  const custom = Boolean(view.from && view.to);
  const [editing, setEditing] = useState(false);
  const now = new Date();
  const [from, setFrom] = useState(() =>
    toLocalInput(view.from ? new Date(view.from) : new Date(now.getTime() - 3_600_000)),
  );
  const [to, setTo] = useState(() => toLocalInput(view.to ? new Date(view.to) : now));
  const items = [
    ...RANGE_PRESETS.map((p) => ({ value: p.value, label: p.label })),
    { value: "custom", label: "Custom range…" },
  ];
  const valid = from !== "" && to !== "" && new Date(from) < new Date(to);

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
        <SelectTrigger aria-label="Time range" className="w-44">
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
            className="h-8 rounded-lg border bg-transparent px-2 text-sm"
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
            className="h-8 rounded-lg border bg-transparent px-2 text-sm"
            value={to}
            onChange={(e) => setTo(e.target.value)}
          />
          <Button
            size="sm"
            disabled={!valid}
            onClick={() => {
              setEditing(false);
              onChange({ from: new Date(from).toISOString(), to: new Date(to).toISOString() });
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
      <span className="text-sm text-muted-foreground">Group by</span>
      {value.map((g) => (
        <span
          key={g}
          className="inline-flex items-center gap-1 rounded-md bg-muted px-2 py-0.5 text-sm"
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
      {value.length === 0 && <span className="text-sm">nothing (total)</span>}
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
      <SelectTrigger aria-label="Metric" className="w-40">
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
      <SelectTrigger aria-label="Number of top groups" className="w-24">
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

/** A two-option toggle for the chart type. */
export function ChartTypeToggle({
  value,
  onChange,
}: {
  value: ChartType;
  onChange: (c: ChartType) => void;
}) {
  return (
    <fieldset className="inline-flex rounded-lg border p-0.5">
      <legend className="sr-only">Chart type</legend>
      {(["area", "line"] as const).map((c) => (
        <button
          key={c}
          type="button"
          aria-pressed={value === c}
          className={`rounded-md px-2 py-0.5 text-sm ${value === c ? "bg-muted font-medium" : "text-muted-foreground"}`}
          onClick={() => onChange(c)}
        >
          {c === "area" ? "Stacked" : "Lines"}
        </button>
      ))}
    </fieldset>
  );
}
