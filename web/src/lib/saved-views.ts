import { queryOptions } from "@tanstack/react-query";
import { apiFetch } from "./api";
import {
  type ExploreSearch,
  searchFromView,
  validateExploreSearch,
  viewFromSearch,
} from "./explore";

/** The version of the view state layout this UI writes (internal/savedviews). */
export const VIEW_STATE_VERSION = 1;

/**
 * A saved view's state: the Explore page's URL search parameters, without
 * the saved view's own ID. The server stores it without interpreting it,
 * so new URL parameters are saved with no change here or on the server.
 */
export interface ViewState {
  version: number;
  search: Record<string, unknown>;
}

/** A saved Explore view (internal/api/savedviews.go). */
export interface SavedView {
  id: number;
  name: string;
  /** Null for a shared view whose owner's account was deleted. */
  owner_id: number | null;
  owner_name: string;
  shared: boolean;
  state: ViewState;
  created_at: string;
  updated_at: string;
  /** The signed-in user's own view. */
  mine: boolean;
  /** The signed-in user may rename, save over, share, or delete it. */
  can_edit: boolean;
}

export interface SavedViewInput {
  name: string;
  shared: boolean;
  state: ViewState;
}

export const savedViewsQueryOptions = queryOptions({
  queryKey: ["saved-views"] as const,
  queryFn: async ({ signal }) =>
    (await apiFetch<{ views: SavedView[] }>("/api/saved-views", { signal })).views,
});

export function createSavedView(view: SavedViewInput): Promise<SavedView> {
  return apiFetch<SavedView>("/api/saved-views", { method: "POST", body: view });
}

export function updateSavedView(id: number, update: Partial<SavedViewInput>): Promise<SavedView> {
  return apiFetch<SavedView>(`/api/saved-views/${id}`, { method: "PATCH", body: update });
}

export function deleteSavedView(id: number): Promise<void> {
  return apiFetch<void>(`/api/saved-views/${id}`, { method: "DELETE" });
}

/**
 * Returns URL search parameters in the form the Explore page writes them:
 * invalid values dropped and without the saved view ID (searchFromView
 * writes the view state only). Defaults are left out unless keepDefaults is
 * set.
 */
function normalSearch(search: Record<string, unknown>, keepDefaults = false) {
  return { ...searchFromView(viewFromSearch(validateExploreSearch(search)), keepDefaults) };
}

/**
 * The view state to save for the page's URL search parameters. Settings
 * that equal the defaults are saved too, so a view doesn't change if a
 * later release changes a default.
 */
export function viewStateFromSearch(search: ExploreSearch): ViewState {
  return { version: VIEW_STATE_VERSION, search: normalSearch({ ...search }, true) };
}

/** Reports whether this UI can open a view's state. */
export function canOpen(view: SavedView): boolean {
  return view.state.version === VIEW_STATE_VERSION;
}

/** The URL search parameters that open a saved view. */
export function searchForView(view: SavedView): ExploreSearch {
  return { ...validateExploreSearch(view.state.search), view: view.id };
}

/** JSON with object keys sorted, so equal objects give equal text. */
function stableJSON(value: unknown): string {
  return JSON.stringify(value, (_key, v: unknown) =>
    v && typeof v === "object" && !Array.isArray(v)
      ? Object.fromEntries(Object.entries(v).sort(([a], [b]) => (a < b ? -1 : a > b ? 1 : 0)))
      : v,
  );
}

/** Reports whether the page's URL shows something other than a saved view. */
export function viewChanged(search: ExploreSearch, view: SavedView): boolean {
  return stableJSON(normalSearch({ ...search })) !== stableJSON(normalSearch(view.state.search));
}
