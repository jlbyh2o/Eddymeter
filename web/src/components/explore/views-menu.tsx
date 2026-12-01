import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { BookmarkIcon, CheckIcon, ChevronDownIcon, UsersIcon } from "lucide-react";
import { useEffect, useState } from "react";
import { Field } from "@/components/field";
import { errorText, FormError } from "@/components/form-error";
import { Button } from "@/components/ui/button";
import { Checkbox } from "@/components/ui/checkbox";
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuGroup,
  DropdownMenuItem,
  DropdownMenuLabel,
  DropdownMenuSeparator,
  DropdownMenuTrigger,
} from "@/components/ui/dropdown-menu";
import type { ExploreSearch } from "@/lib/explore";
import {
  canOpen,
  createSavedView,
  deleteSavedView,
  type SavedView,
  savedViewsQueryOptions,
  searchForView,
  updateSavedView,
  viewChanged,
  viewStateFromSearch,
} from "@/lib/saved-views";

interface ViewsMenuProps {
  /** The Explore page's URL search parameters. */
  search: ExploreSearch;
  /** Shows other URL search parameters; replace keeps the browser history entry. */
  onNavigate: (search: ExploreSearch, replace?: boolean) => void;
}

type Open = "save-as" | "rename" | "delete" | undefined;

/**
 * The Explore page's Views menu: open, save, rename, share, and delete
 * saved views. The loaded view's ID is in the URL as `view`.
 */
export function ViewsMenu({ search, onNavigate }: ViewsMenuProps) {
  const queryClient = useQueryClient();
  const views = useQuery(savedViewsQueryOptions);
  const [open, setOpen] = useState<Open>();
  const loaded = views.data?.find((v) => v.id === search.view);
  const changed = loaded !== undefined && viewChanged(search, loaded);
  const mine = views.data?.filter((v) => v.mine) ?? [];

  // Drop the ID of a view that was deleted, unshared, or is someone else's
  // personal view, so it doesn't follow the page into copied links.
  const stale = views.data !== undefined && search.view !== undefined && loaded === undefined;
  useEffect(() => {
    if (stale) {
      const { view: _, ...rest } = search;
      onNavigate(rest, true);
    }
  }, [stale, search, onNavigate]);
  const shared = views.data?.filter((v) => !v.mine) ?? [];

  const update = useMutation({
    mutationFn: ({ id, ...patch }: { id: number; shared?: boolean; save?: true }) =>
      updateSavedView(id, {
        shared: patch.shared,
        state: patch.save ? viewStateFromSearch(search) : undefined,
      }),
    onSuccess: () => queryClient.invalidateQueries({ queryKey: savedViewsQueryOptions.queryKey }),
  });

  const item = (v: SavedView) => (
    <DropdownMenuItem
      key={v.id}
      disabled={!canOpen(v)}
      onClick={() => {
        update.reset();
        onNavigate(searchForView(v));
      }}
      className="items-start"
    >
      <CheckIcon className={v.id === loaded?.id ? "mt-0.5" : "invisible mt-0.5"} />
      <span className="flex min-w-0 flex-col">
        <span className="truncate">{v.name}</span>
        {(!v.mine || v.shared) && (
          <span className="text-xs text-muted-foreground">
            {v.mine
              ? "Shared with everyone"
              : v.owner_name
                ? `By ${v.owner_name}`
                : "By a deleted user"}
            {!canOpen(v) && " · saved by a newer version of Eddymeter"}
          </span>
        )}
      </span>
    </DropdownMenuItem>
  );

  return (
    <div className="flex flex-col items-end gap-1">
      <DropdownMenu>
        <DropdownMenuTrigger render={<Button variant="outline" size="sm" />}>
          <BookmarkIcon data-icon="inline-start" />
          <span className="max-w-48 truncate">{loaded ? loaded.name : "Views"}</span>
          {changed && (
            <span className="text-muted-foreground" title="Unsaved changes">
              <span aria-hidden="true">•</span>
              <span className="sr-only">(unsaved changes)</span>
            </span>
          )}
          <ChevronDownIcon data-icon="inline-end" />
        </DropdownMenuTrigger>
        <DropdownMenuContent className="w-72" align="end">
          <DropdownMenuGroup>
            <DropdownMenuLabel>My views</DropdownMenuLabel>
            {mine.map(item)}
            {mine.length === 0 && (
              <DropdownMenuItem disabled>
                {views.isPending ? "Loading…" : "No saved views yet"}
              </DropdownMenuItem>
            )}
          </DropdownMenuGroup>
          {shared.length > 0 && (
            <DropdownMenuGroup>
              <DropdownMenuLabel>Shared</DropdownMenuLabel>
              {shared.map(item)}
            </DropdownMenuGroup>
          )}
          <DropdownMenuSeparator />
          <DropdownMenuGroup>
            {loaded?.can_edit && (
              <DropdownMenuItem
                disabled={!changed}
                onClick={() => update.mutate({ id: loaded.id, save: true })}
              >
                Save “{loaded.name}”
              </DropdownMenuItem>
            )}
            <DropdownMenuItem onClick={() => setOpen("save-as")}>
              {loaded ? "Save as new view…" : "Save view…"}
            </DropdownMenuItem>
            {loaded?.can_edit && (
              <>
                <DropdownMenuItem onClick={() => setOpen("rename")}>Rename…</DropdownMenuItem>
                {loaded.mine && (
                  <DropdownMenuItem
                    onClick={() => update.mutate({ id: loaded.id, shared: !loaded.shared })}
                  >
                    <UsersIcon />
                    {loaded.shared ? "Stop sharing" : "Share with everyone"}
                  </DropdownMenuItem>
                )}
                <DropdownMenuItem variant="destructive" onClick={() => setOpen("delete")}>
                  Delete…
                </DropdownMenuItem>
              </>
            )}
          </DropdownMenuGroup>
        </DropdownMenuContent>
      </DropdownMenu>
      {update.error && (
        <p role="alert" className="text-sm text-destructive">
          {errorText(update.error)}
        </p>
      )}
      {views.error && (
        <p role="alert" className="text-sm text-destructive">
          Saved views failed to load: {errorText(views.error)}
        </p>
      )}

      <SaveViewDialog
        key={open === "rename" ? `rename-${loaded?.id}` : "save-as"}
        view={open === "rename" ? loaded : undefined}
        search={search}
        open={open === "save-as" || (open === "rename" && loaded !== undefined)}
        onOpenChange={(next) => !next && setOpen(undefined)}
        onCreated={(v) => onNavigate({ ...search, view: v.id }, true)}
      />
      {loaded && (
        <DeleteViewDialog
          view={loaded}
          open={open === "delete"}
          onOpenChange={(next) => !next && setOpen(undefined)}
          onDeleted={() => {
            const { view: _, ...rest } = search;
            onNavigate(rest, true);
          }}
        />
      )}
    </div>
  );
}

interface DialogProps {
  open: boolean;
  onOpenChange: (open: boolean) => void;
}

/**
 * Saves the page as a new view, or renames view if given. Mount it with a
 * key per view so the form starts from that view's name.
 */
export function SaveViewDialog({
  view,
  search,
  open,
  onOpenChange,
  onCreated,
}: DialogProps & {
  view?: SavedView;
  search: ExploreSearch;
  onCreated: (view: SavedView) => void;
}) {
  const queryClient = useQueryClient();
  const [name, setName] = useState(view?.name ?? "");
  const [shared, setShared] = useState(false);
  const mutation = useMutation({
    mutationFn: () =>
      view
        ? updateSavedView(view.id, { name })
        : createSavedView({ name, shared, state: viewStateFromSearch(search) }),
    onSuccess: async (saved) => {
      await queryClient.invalidateQueries({ queryKey: savedViewsQueryOptions.queryKey });
      if (!view) {
        onCreated(saved);
      }
      close(false);
    },
  });

  function close(next: boolean) {
    if (!next) {
      setName(view?.name ?? "");
      setShared(false);
      mutation.reset();
    }
    onOpenChange(next);
  }

  return (
    <Dialog open={open} onOpenChange={close}>
      <DialogContent>
        <form
          className="grid gap-4"
          onSubmit={(event) => {
            event.preventDefault();
            mutation.mutate();
          }}
        >
          <DialogHeader>
            <DialogTitle>{view ? `Rename ${view.name}` : "Save view"}</DialogTitle>
            <DialogDescription>
              {view
                ? "Give the view a new name."
                : "Saves the filter, time range, grouping, metric, and chart. A relative range such as the last 7 days stays relative."}
            </DialogDescription>
          </DialogHeader>
          <FormError message={errorText(mutation.error)} />
          <Field
            id="view-name"
            label="Name"
            autoComplete="off"
            required
            placeholder="Top talkers this week"
            value={name}
            onChange={(event) => setName(event.target.value)}
          />
          {!view && (
            <label
              htmlFor="view-shared"
              className="inline-flex cursor-pointer items-center gap-2 text-sm"
            >
              <Checkbox
                id="view-shared"
                checked={shared}
                onChange={(event) => setShared(event.target.checked)}
              />
              Share with everyone
            </label>
          )}
          <DialogFooter>
            <Button type="button" variant="outline" onClick={() => close(false)}>
              Cancel
            </Button>
            <Button type="submit" disabled={mutation.isPending}>
              {view ? "Rename" : "Save"}
            </Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  );
}

/** Confirms deleting a saved view. */
export function DeleteViewDialog({
  view,
  open,
  onOpenChange,
  onDeleted,
}: DialogProps & { view: SavedView; onDeleted: () => void }) {
  const queryClient = useQueryClient();
  const mutation = useMutation({
    mutationFn: () => deleteSavedView(view.id),
    onSuccess: async () => {
      onDeleted();
      onOpenChange(false);
      await queryClient.invalidateQueries({ queryKey: savedViewsQueryOptions.queryKey });
    },
  });

  return (
    <Dialog
      open={open}
      onOpenChange={(next) => {
        if (!next) {
          mutation.reset();
        }
        onOpenChange(next);
      }}
    >
      <DialogContent>
        <DialogHeader>
          <DialogTitle>Delete {view.name}?</DialogTitle>
          <DialogDescription>
            {view.shared
              ? "Everyone loses this shared view. This cannot be undone."
              : "This cannot be undone."}
          </DialogDescription>
        </DialogHeader>
        <FormError message={errorText(mutation.error)} />
        <DialogFooter>
          <Button type="button" variant="outline" onClick={() => onOpenChange(false)}>
            Cancel
          </Button>
          <Button
            type="button"
            variant="destructive"
            disabled={mutation.isPending}
            onClick={() => mutation.mutate()}
          >
            Delete view
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}
