import { useQuery } from "@tanstack/react-query";
import { CodeIcon, ListFilterIcon, PlusIcon, XIcon } from "lucide-react";
import { useEffect, useId, useRef, useState } from "react";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "@/components/ui/select";
import {
  type BuilderItem,
  type Chip,
  type ChipDraft,
  type ChipValue,
  type Completion,
  chipText,
  completeFilter,
  composeFilter,
  draftsFromBuilder,
  type FieldCatalog,
  fetchValues,
  type ItemDraft,
  type Op,
  opTakesList,
  type ParsedFilter,
  type Problem,
  parseFilterQueryOptions,
  valueText,
} from "@/lib/explore";
import { ignoreShortcut } from "@/lib/shortcuts";
import { useDebounced } from "@/lib/use-debounced";

interface FilterBarProps {
  /** The applied filter text. */
  text: string;
  /** The server's description of text. */
  parsed: ParsedFilter | undefined;
  catalog: FieldCatalog | undefined;
  /** Called with new filter text to apply. */
  onChange: (text: string) => void;
}

/** Where the chip editor is open: a new chip, a chip, or a chip in an OR group. */
type EditTarget = { item: number; chip?: number; addToGroup?: boolean } | { item: "new" };

/**
 * The filter bar: chips (ANDed, with OR groups and read-only text chips for
 * anything else) and a text mode. Both edit the same filter: every change is
 * written as text and parsed by the server.
 */
export function FilterBar({ text, parsed, catalog, onChange }: FilterBarProps) {
  const [mode, setMode] = useState<"builder" | "text">("builder");
  const [editing, setEditing] = useState<EditTarget | null>(null);
  const builder = parsed?.builder ?? null;
  // A filter with a syntax error has no builder form; show it as text.
  const textMode = mode === "text" || (parsed !== undefined && builder === null && text !== "");

  // Press '/' outside form controls to start filtering immediately.
  useEffect(() => {
    const onKeyDown = (event: KeyboardEvent) => {
      if (event.key !== "/" || ignoreShortcut(event)) {
        return;
      }
      event.preventDefault();
      if (textMode) {
        document.querySelector<HTMLInputElement>('input[aria-label="Filter"]')?.focus();
      } else if (catalog) {
        setEditing({ item: "new" });
      } else {
        setMode("text");
      }
    };
    window.addEventListener("keydown", onKeyDown);
    return () => window.removeEventListener("keydown", onKeyDown);
  }, [textMode, catalog]);

  if (textMode) {
    return (
      <div className="space-y-2">
        <TextFilter
          applied={text}
          onApply={(t) => {
            onChange(t);
          }}
          onBuilder={builder ? () => setMode("builder") : undefined}
        />
        {parsed && text !== "" && <Problems problems={parsed.problems} />}
      </div>
    );
  }

  const items = builder ? draftsFromBuilder(builder) : [];
  const apply = (next: ItemDraft[]) => {
    setEditing(null);
    onChange(composeFilter(next));
  };
  const remove = (i: number, chip?: number) => {
    const next = items.slice();
    const it = next[i];
    if (chip !== undefined && it?.kind === "or") {
      next[i] = { kind: "or", chips: it.chips.filter((_, j) => j !== chip) };
    } else {
      next.splice(i, 1);
    }
    apply(next);
  };
  const save = (target: EditTarget, chip: ChipDraft) => {
    const next = items.slice();
    if (target.item === "new") {
      next.push({ kind: "chip", chip });
    } else {
      const it = next[target.item];
      if (!it) {
        return;
      }
      if (it.kind === "chip" && target.addToGroup) {
        next[target.item] = { kind: "or", chips: [it.chip, chip] };
      } else if (it.kind === "chip") {
        next[target.item] = { kind: "chip", chip };
      } else if (it.kind === "or" && target.addToGroup) {
        next[target.item] = { kind: "or", chips: [...it.chips, chip] };
      } else if (it.kind === "or" && target.chip !== undefined) {
        const chips = it.chips.slice();
        chips[target.chip] = chip;
        next[target.item] = { kind: "or", chips };
      }
    }
    apply(next);
  };
  const editingChip = (): ChipDraft | undefined => {
    if (!editing || editing.item === "new" || ("addToGroup" in editing && editing.addToGroup)) {
      return undefined;
    }
    const it = items[editing.item];
    if (it?.kind === "chip") {
      return it.chip;
    }
    if (it?.kind === "or" && editing.chip !== undefined) {
      return it.chips[editing.chip];
    }
    return undefined;
  };

  return (
    <div className="space-y-2">
      <div className="flex flex-wrap items-center gap-2 rounded-lg border bg-background/60 p-2">
        <ListFilterIcon className="ml-0.5 size-4 text-muted-foreground" aria-hidden />
        {(builder ?? []).length === 0 && (
          <span className="text-sm text-muted-foreground">All traffic</span>
        )}
        {(builder ?? []).map((it, i) => (
          <BuilderChip
            // biome-ignore lint/suspicious/noArrayIndexKey: items have no identity besides position
            key={i}
            item={it}
            onEdit={(chip) => setEditing({ item: i, chip })}
            onAddOr={() => setEditing({ item: i, addToGroup: true })}
            onRemove={(chip) => remove(i, chip)}
            onText={() => setMode("text")}
          />
        ))}
        <Button
          variant="ghost"
          size="sm"
          onClick={() => setEditing({ item: "new" })}
          title="Add a filter (/)"
        >
          <PlusIcon data-icon="inline-start" />
          Add filter
          <kbd className="ml-1 hidden rounded border bg-muted px-1 font-mono text-[10px] text-muted-foreground sm:inline">
            /
          </kbd>
        </Button>
        <Button
          variant="ghost"
          size="sm"
          className="ml-auto"
          onClick={() => setMode("text")}
          title="Edit the filter as text"
        >
          <CodeIcon data-icon="inline-start" />
          Text
        </Button>
      </div>
      {editing && catalog && (
        <ChipEditor
          key={JSON.stringify(editing)}
          catalog={catalog}
          initial={editingChip()}
          title={
            editing.item === "new"
              ? "Add a filter"
              : "addToGroup" in editing && editing.addToGroup
                ? "Add an alternative (or)"
                : "Edit filter"
          }
          onCancel={() => setEditing(null)}
          onSave={(chip) => save(editing, chip)}
        />
      )}
      {parsed && <Problems problems={parsed.problems} />}
    </div>
  );
}

function chipLabel(c: Chip) {
  return (
    <>
      <span className="text-muted-foreground">{c.field_label}</span>{" "}
      <span className="text-muted-foreground">{c.op_label}</span>{" "}
      <span className="font-medium">{c.values.map((v) => v.label).join(", ")}</span>
    </>
  );
}

function BuilderChip({
  item,
  onEdit,
  onAddOr,
  onRemove,
  onText,
}: {
  item: BuilderItem;
  onEdit: (chip?: number) => void;
  onAddOr: () => void;
  onRemove: (chip?: number) => void;
  onText: () => void;
}) {
  if (item.kind === "text") {
    return (
      <ChipShell onRemove={() => onRemove()}>
        <button
          type="button"
          className="font-mono text-xs"
          onClick={onText}
          title="This part can only be edited as text"
        >
          {item.text}
        </button>
      </ChipShell>
    );
  }
  if (item.kind === "chip") {
    return (
      <ChipShell onRemove={() => onRemove()} onAddOr={onAddOr}>
        <button type="button" className="text-left" onClick={() => onEdit()} title={item.text}>
          {chipLabel(item.chip)}
        </button>
      </ChipShell>
    );
  }
  return (
    <span className="inline-flex flex-wrap items-center gap-1 rounded-lg border border-dashed px-1 py-0.5">
      {item.chips.map((c, j) => (
        <span key={c.text} className="inline-flex items-center gap-1">
          {j > 0 && <span className="text-xs text-muted-foreground">or</span>}
          <ChipShell onRemove={() => onRemove(j)}>
            <button type="button" className="text-left" onClick={() => onEdit(j)} title={c.text}>
              {chipLabel(c)}
            </button>
          </ChipShell>
        </span>
      ))}
      <button
        type="button"
        className="rounded px-1 text-xs text-muted-foreground hover:bg-muted hover:text-foreground"
        onClick={onAddOr}
      >
        + or
      </button>
    </span>
  );
}

function ChipShell({
  children,
  onRemove,
  onAddOr,
}: {
  children: React.ReactNode;
  onRemove: () => void;
  onAddOr?: () => void;
}) {
  return (
    <span className="inline-flex items-center gap-1 rounded-md bg-muted px-2 py-0.5 text-sm">
      {children}
      {onAddOr && (
        <button
          type="button"
          className="rounded px-0.5 text-xs text-muted-foreground hover:text-foreground"
          onClick={onAddOr}
          title="Add an alternative (or)"
        >
          or
        </button>
      )}
      <button
        type="button"
        className="rounded text-muted-foreground hover:text-foreground"
        onClick={onRemove}
        aria-label="Remove filter"
      >
        <XIcon className="size-3.5" />
      </button>
    </span>
  );
}

/** The chip editor: pick a field, an operator, and values. */
function ChipEditor({
  catalog,
  initial,
  title,
  onCancel,
  onSave,
}: {
  catalog: FieldCatalog;
  initial?: ChipDraft;
  title: string;
  onCancel: () => void;
  onSave: (chip: ChipDraft) => void;
}) {
  const fieldId = useId();
  const opId = useId();
  const valueId = useId();
  const [field, setField] = useState(initial?.field ?? "internal.host");
  const def = catalog.fields.find((f) => f.name === field);
  const [op, setOp] = useState<Op>(initial?.op ?? def?.operators[0] ?? "=");
  const [values, setValues] = useState<ChipValue[]>(initial?.values ?? []);
  const [typed, setTyped] = useState("");
  const [open, setOpen] = useState(false);
  const q = useDebounced(typed, 150);
  const suggestions = useQuery({
    queryKey: ["filter-values", field, op, q],
    queryFn: ({ signal }) => fetchValues(field, op, q, signal),
    enabled: open,
    staleTime: 30_000,
  });
  const list = opTakesList(op);

  const add = (v: ChipValue) => {
    setValues((cur) => (list ? [...cur.filter((x) => x.text !== v.text), v] : [v]));
    setTyped("");
  };
  const pendingValues = () => {
    const t = typed.trim();
    return t === ""
      ? values
      : list
        ? [...values, { text: valueText(t), label: t }]
        : [{ text: valueText(t), label: t }];
  };
  const canSave = pendingValues().length > 0;

  const fieldItems = catalog.fields.map((f) => ({
    value: f.name,
    label: `${f.label} (${f.name})`,
  }));
  const opItems = (def?.operators ?? []).map((o) => ({
    value: o,
    label: catalog.operators[o] ?? o,
  }));

  return (
    <div className="space-y-3 rounded-lg border bg-card p-3">
      <div className="text-sm font-medium">{title}</div>
      <div className="grid gap-3 md:grid-cols-[minmax(0,16rem)_minmax(0,12rem)_1fr]">
        <div className="grid gap-1">
          <label htmlFor={fieldId} className="text-xs text-muted-foreground">
            Field
          </label>
          <Select
            items={fieldItems}
            value={field}
            onValueChange={(v) => {
              if (!v) return;
              setField(v);
              const nd = catalog.fields.find((f) => f.name === v);
              if (nd && !nd.operators.includes(op)) {
                setOp(nd.operators[0] ?? "=");
              }
              setValues([]);
            }}
          >
            <SelectTrigger id={fieldId} className="w-full">
              <SelectValue />
            </SelectTrigger>
            <SelectContent>
              {fieldItems.map((f) => (
                <SelectItem key={f.value} value={f.value}>
                  {f.label}
                </SelectItem>
              ))}
            </SelectContent>
          </Select>
        </div>
        <div className="grid gap-1">
          <label htmlFor={opId} className="text-xs text-muted-foreground">
            Operator
          </label>
          <Select
            items={opItems}
            value={op}
            onValueChange={(v) => {
              if (!v) return;
              setOp(v as Op);
              if (!opTakesList(v as Op)) {
                setValues((cur) => cur.slice(0, 1));
              }
            }}
          >
            <SelectTrigger id={opId} className="w-full">
              <SelectValue />
            </SelectTrigger>
            <SelectContent>
              {opItems.map((o) => (
                <SelectItem key={o.value} value={o.value}>
                  {o.label}
                </SelectItem>
              ))}
            </SelectContent>
          </Select>
        </div>
        <div className="relative grid gap-1">
          <label htmlFor={valueId} className="text-xs text-muted-foreground">
            {list ? "Values" : "Value"}
          </label>
          <div className="flex flex-wrap items-center gap-1 rounded-lg border px-1.5 py-1">
            {values.map((v) => (
              <span
                key={v.text}
                className="inline-flex items-center gap-1 rounded bg-muted px-1.5 text-sm"
              >
                {v.label}
                <button
                  type="button"
                  aria-label={`Remove ${v.label}`}
                  onClick={() => setValues((cur) => cur.filter((x) => x.text !== v.text))}
                >
                  <XIcon className="size-3" />
                </button>
              </span>
            ))}
            <input
              id={valueId}
              className="min-w-24 flex-1 bg-transparent text-sm outline-none"
              value={typed}
              placeholder={def?.hint}
              autoComplete="off"
              onFocus={() => setOpen(true)}
              onBlur={() => setTimeout(() => setOpen(false), 150)}
              onChange={(e) => {
                setTyped(e.target.value);
                setOpen(true);
              }}
              onKeyDown={(e) => {
                if (e.key === "Enter") {
                  e.preventDefault();
                  if (typed.trim() !== "" && list) {
                    add({ text: valueText(typed), label: typed.trim() });
                  } else if (canSave) {
                    onSave({ field, op, values: pendingValues() });
                  }
                } else if (e.key === "Escape") {
                  onCancel();
                } else if (e.key === "Backspace" && typed === "" && values.length > 0) {
                  setValues((cur) => cur.slice(0, -1));
                }
              }}
            />
          </div>
          {open && (suggestions.data?.length ?? 0) > 0 && (
            <ul className="absolute top-full z-20 mt-1 max-h-64 w-full overflow-auto rounded-lg border bg-popover p-1 text-sm shadow-md">
              {suggestions.data?.map((s) => (
                <li key={s.insert}>
                  <button
                    type="button"
                    className="flex w-full items-center justify-between gap-2 rounded px-2 py-1 text-left hover:bg-muted"
                    onMouseDown={(e) => e.preventDefault()}
                    onClick={() => add({ text: s.insert, label: s.label })}
                  >
                    <span className="truncate">{s.label}</span>
                    {s.detail && <span className="text-xs text-muted-foreground">{s.detail}</span>}
                  </button>
                </li>
              ))}
            </ul>
          )}
        </div>
      </div>
      {def && <p className="text-xs text-muted-foreground">{def.description}</p>}
      <div className="flex items-center gap-2">
        <Button
          size="sm"
          disabled={!canSave}
          onClick={() => onSave({ field, op, values: pendingValues() })}
        >
          Apply
        </Button>
        <Button size="sm" variant="ghost" onClick={onCancel}>
          Cancel
        </Button>
        {canSave && (
          <code className="ml-auto truncate text-xs text-muted-foreground">
            {chipText({ field, op, values: pendingValues() })}
          </code>
        )}
      </div>
    </div>
  );
}

/** Text mode, with autocomplete and live validation. */
function TextFilter({
  applied,
  onApply,
  onBuilder,
}: {
  applied: string;
  onApply: (text: string) => void;
  onBuilder?: () => void;
}) {
  const [draft, setDraft] = useState(applied);
  const [cursor, setCursor] = useState(applied.length);
  // A completion's offsets are for the text it was computed for.
  const [completion, setCompletion] = useState<(Completion & { text: string }) | null>(null);
  const [active, setActive] = useState(0);
  const input = useRef<HTMLInputElement>(null);
  useEffect(() => setDraft(applied), [applied]);

  const debounced = useDebounced(draft, 250);
  const check = useQuery({ ...parseFilterQueryOptions(debounced), enabled: debounced !== applied });
  const debouncedCursor = useDebounced(`${cursor}:${draft}`, 120);
  useEffect(() => {
    const [c, ...rest] = debouncedCursor.split(":");
    const text = rest.join(":");
    if (document.activeElement !== input.current) {
      return;
    }
    const ctrl = new AbortController();
    completeFilter(text, Number(c), ctrl.signal)
      .then((res) => {
        setCompletion(res.items.length > 0 ? { ...res, text } : null);
        setActive(0);
      })
      .catch(() => {});
    return () => ctrl.abort();
  }, [debouncedCursor]);

  const accept = (i: number) => {
    if (!completion || completion.text !== draft) return;
    const item = completion.items[i];
    if (!item) return;
    const suffix = item.kind === "keyword" && item.insert === "(" ? "" : " ";
    const next =
      draft.slice(0, completion.start) + item.insert + suffix + draft.slice(completion.end);
    const pos = completion.start + item.insert.length + suffix.length;
    setDraft(next);
    setCursor(pos);
    setCompletion(null);
    requestAnimationFrame(() => input.current?.setSelectionRange(pos, pos));
  };

  // Problem offsets are for the checked text, so show them only while the
  // draft still matches it.
  const problems = draft === applied || debounced !== draft ? null : check.data?.problems;
  return (
    <div className="space-y-2">
      <div className="relative">
        <div className="flex items-center gap-2 rounded-lg border bg-background/60 p-2">
          <CodeIcon className="ml-0.5 size-4 text-muted-foreground" aria-hidden />
          <Input
            ref={input}
            aria-label="Filter"
            className="border-0 font-mono shadow-none focus-visible:ring-0"
            value={draft}
            spellCheck={false}
            autoComplete="off"
            placeholder='For example: direction = outbound and remote.as = "Cloudflare"'
            onChange={(e) => {
              setDraft(e.target.value);
              setCursor(e.target.selectionStart ?? e.target.value.length);
            }}
            onSelect={(e) => setCursor(e.currentTarget.selectionStart ?? 0)}
            onBlur={() => setTimeout(() => setCompletion(null), 150)}
            onKeyDown={(e) => {
              if (completion && completion.text === draft) {
                if (e.key === "ArrowDown") {
                  e.preventDefault();
                  setActive((a) => (a + 1) % completion.items.length);
                  return;
                }
                if (e.key === "ArrowUp") {
                  e.preventDefault();
                  setActive((a) => (a - 1 + completion.items.length) % completion.items.length);
                  return;
                }
                if (e.key === "Tab") {
                  e.preventDefault();
                  accept(active);
                  return;
                }
                if (e.key === "Escape") {
                  setCompletion(null);
                  return;
                }
              }
              if (e.key === "Enter") {
                e.preventDefault();
                setCompletion(null);
                onApply(draft.trim());
              }
            }}
          />
          <Button size="sm" onClick={() => onApply(draft.trim())} disabled={draft === applied}>
            Apply
          </Button>
          {onBuilder && (
            <Button size="sm" variant="ghost" onClick={onBuilder} title="Edit the filter as chips">
              <ListFilterIcon data-icon="inline-start" />
              Builder
            </Button>
          )}
        </div>
        {completion && completion.text === draft && (
          <ul className="absolute top-full z-20 mt-1 max-h-64 w-full max-w-xl overflow-auto rounded-lg border bg-popover p-1 text-sm shadow-md">
            {completion.items.map((it, i) => (
              <li key={`${it.kind}:${it.insert}`}>
                <button
                  type="button"
                  className={`flex w-full items-center justify-between gap-2 rounded px-2 py-1 text-left font-mono ${i === active ? "bg-muted" : ""}`}
                  onMouseDown={(e) => e.preventDefault()}
                  onClick={() => accept(i)}
                >
                  <span className="truncate">{it.label}</span>
                  {it.detail && (
                    <span className="font-sans text-xs text-muted-foreground">{it.detail}</span>
                  )}
                </button>
              </li>
            ))}
          </ul>
        )}
      </div>
      <p className="text-xs text-muted-foreground">
        Press Tab to complete, Enter to apply. See the{" "}
        <a
          className="underline"
          href="https://github.com/jlbyh2o/Eddymeter/blob/master/docs/filter-language.md"
          target="_blank"
          rel="noreferrer"
        >
          filter language
        </a>
        .
      </p>
      {problems && (
        <Problems
          problems={problems}
          text={draft}
          onFix={(fix) => setDraft(draft.slice(0, fix.start) + fix.replace + draft.slice(fix.end))}
        />
      )}
    </div>
  );
}

/** Lists a filter's problems, with the text they point at and one-click fixes. */
export function Problems({
  problems,
  text,
  onFix,
}: {
  problems: Problem[];
  text?: string;
  onFix?: (fix: NonNullable<Problem["fixes"]>[number]) => void;
}) {
  if (problems.length === 0) {
    return null;
  }
  return (
    <ul className="space-y-1 text-sm">
      {problems.map((p) => (
        <li
          key={`${p.code}:${p.start}:${p.message}`}
          className={p.severity === "error" ? "text-destructive" : "text-muted-foreground"}
        >
          {text !== undefined && p.end > p.start && (
            <code className="mr-2 rounded bg-destructive/10 px-1">
              {text.slice(p.start, p.end)}
            </code>
          )}
          {p.message}
          {p.hint && <span className="text-muted-foreground"> {p.hint}</span>}
          {onFix &&
            p.fixes?.map((f) => (
              <Button
                key={`${f.start}:${f.replace}`}
                variant="link"
                size="sm"
                className="h-auto px-1"
                onClick={() => onFix(f)}
              >
                Use {f.replace.trim() || "fix"}
              </Button>
            ))}
        </li>
      ))}
    </ul>
  );
}
