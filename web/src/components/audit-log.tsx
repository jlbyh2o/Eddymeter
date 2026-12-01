import { useInfiniteQuery, useQuery } from "@tanstack/react-query";
import { useState } from "react";
import { errorText, FormError } from "@/components/form-error";
import { TableCard } from "@/components/page-layout";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent } from "@/components/ui/card";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "@/components/ui/select";
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from "@/components/ui/table";
import {
  type AuditEntry,
  type AuditFilters,
  type AuditRange,
  actionFilters,
  auditLogQueryOptions,
  auditTarget,
  noAuditFilters,
  rangeFilters,
} from "@/lib/audit-log";
import { formatDateTime, useTimeZone } from "@/lib/settings";
import { useDebounced } from "@/lib/use-debounced";
import { usersQueryOptions } from "@/lib/users";

/** The filters and the table of entries, newest first. */
export function AuditLog() {
  const [filters, setFilters] = useState<AuditFilters>(noAuditFilters);
  // Typing a username waits for a pause before searching.
  const actor = useDebounced(filters.actor, 300);
  const query = useInfiniteQuery(auditLogQueryOptions({ ...filters, actor }));
  const users = useQuery(usersQueryOptions);
  const timeZone = useTimeZone();
  const entries = query.data?.pages.flatMap((page) => page.entries) ?? [];
  const filtered = filters.actor.trim() !== "" || filters.action !== "" || filters.range !== "all";

  return (
    <div className="space-y-4">
      <Card size="sm" className="shadow-2xs">
        <CardContent className="flex flex-wrap items-end gap-3">
          <div className="grid gap-1.5">
            <Label htmlFor="audit-actor">User</Label>
            <Input
              id="audit-actor"
              className="w-48"
              placeholder="Any user"
              list="audit-actor-names"
              autoComplete="off"
              value={filters.actor}
              onChange={(event) => setFilters({ ...filters, actor: event.target.value })}
            />
            <datalist id="audit-actor-names">
              {users.data?.map((u) => (
                <option key={u.id} value={u.username} />
              ))}
            </datalist>
          </div>
          <div className="grid gap-1.5">
            <Label htmlFor="audit-action">Action</Label>
            <Select
              items={actionFilters}
              value={filters.action}
              onValueChange={(action) => setFilters({ ...filters, action: action ?? "" })}
            >
              <SelectTrigger id="audit-action" className="w-64">
                <SelectValue />
              </SelectTrigger>
              <SelectContent>
                {actionFilters.map((item) => (
                  <SelectItem key={item.value} value={item.value}>
                    {item.label}
                  </SelectItem>
                ))}
              </SelectContent>
            </Select>
          </div>
          <div className="grid gap-1.5">
            <Label htmlFor="audit-range">Time</Label>
            <Select
              items={rangeFilters}
              value={filters.range}
              onValueChange={(range) =>
                setFilters({ ...filters, range: (range ?? "all") as AuditRange })
              }
            >
              <SelectTrigger id="audit-range" className="w-40">
                <SelectValue />
              </SelectTrigger>
              <SelectContent>
                {rangeFilters.map((item) => (
                  <SelectItem key={item.value} value={item.value}>
                    {item.label}
                  </SelectItem>
                ))}
              </SelectContent>
            </Select>
          </div>
          {filtered && (
            <Button variant="ghost" onClick={() => setFilters(noAuditFilters)}>
              Clear filters
            </Button>
          )}
        </CardContent>
      </Card>

      <FormError message={errorText(query.error)} />

      <TableCard className="shadow-2xs">
        <Table>
          <TableHeader>
            <TableRow className="hover:bg-transparent">
              <TableHead className="w-44">Time</TableHead>
              <TableHead>User</TableHead>
              <TableHead>Action</TableHead>
              <TableHead>Details</TableHead>
              <TableHead>Address</TableHead>
            </TableRow>
          </TableHeader>
          <TableBody>
            {entries.map((entry) => (
              <AuditRow key={entry.id} entry={entry} timeZone={timeZone} />
            ))}
            {query.isSuccess && entries.length === 0 && (
              <TableRow>
                <TableCell colSpan={5} className="py-8 text-center text-muted-foreground">
                  {filtered ? "No entries match these filters." : "No entries yet."}
                </TableCell>
              </TableRow>
            )}
          </TableBody>
        </Table>
      </TableCard>

      {query.hasNextPage && (
        <Button
          variant="outline"
          disabled={query.isFetchingNextPage}
          onClick={() => void query.fetchNextPage()}
        >
          {query.isFetchingNextPage ? "Loading…" : "Show older entries"}
        </Button>
      )}
    </div>
  );
}

function AuditRow({ entry, timeZone }: { entry: AuditEntry; timeZone: string }) {
  const failed = entry.action.endsWith("_failed");
  const target = auditTarget(entry);
  return (
    <TableRow>
      <TableCell className="whitespace-nowrap text-muted-foreground">
        <time dateTime={entry.time}>{formatDateTime(entry.time, timeZone)}</time>
      </TableCell>
      <TableCell className="font-medium">
        {entry.actor_name || <span className="text-muted-foreground">—</span>}
      </TableCell>
      <TableCell>
        <Badge variant={failed ? "destructive" : "secondary"} className="font-mono">
          {entry.action}
        </Badge>
      </TableCell>
      <TableCell className="whitespace-normal">
        {entry.summary}
        {target && <span className="text-muted-foreground"> · {target}</span>}
      </TableCell>
      <TableCell className="font-mono text-xs text-muted-foreground">
        {entry.client_addr || "—"}
      </TableCell>
    </TableRow>
  );
}
