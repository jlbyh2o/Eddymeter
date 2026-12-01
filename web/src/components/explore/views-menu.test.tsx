import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";
import type { ExploreSearch } from "@/lib/explore";
import type { SavedView } from "@/lib/saved-views";
import { ViewsMenu } from "./views-menu";

afterEach(() => {
  vi.unstubAllGlobals();
});

function view(id: number, name: string, extra: Partial<SavedView> = {}): SavedView {
  return {
    id,
    name,
    owner_id: 1,
    owner_name: "alice",
    shared: false,
    state: { version: 1, search: { r: "7d" } },
    created_at: "2026-11-30T12:00:00Z",
    updated_at: "2026-11-30T12:00:00Z",
    mine: true,
    can_edit: true,
    ...extra,
  };
}

const views = [
  view(1, "Top talkers"),
  view(2, "Office", { shared: true }),
  view(3, "Guest Wi-Fi", {
    owner_id: 2,
    owner_name: "Bob B",
    shared: true,
    mine: false,
    can_edit: false,
  }),
];

interface Call {
  path: string;
  method: string;
  body?: unknown;
}

/** Answers the list with views, and records and answers changes. */
function mockAPI(
  list: SavedView[],
  answer: (call: Call) => Response = () => Response.json(list[0]),
) {
  const calls: Call[] = [];
  vi.stubGlobal(
    "fetch",
    vi.fn(async (path: string, init?: RequestInit) => {
      const call = {
        path,
        method: init?.method ?? "GET",
        body: init?.body ? JSON.parse(init.body as string) : undefined,
      };
      if (call.method === "GET") {
        return Response.json({ views: list });
      }
      calls.push(call);
      return answer(call);
    }),
  );
  return calls;
}

function renderMenu(search: ExploreSearch) {
  const onNavigate = vi.fn();
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false }, mutations: { retry: false } },
  });
  render(
    <QueryClientProvider client={client}>
      <ViewsMenu search={search} onNavigate={onNavigate} />
    </QueryClientProvider>,
  );
  return onNavigate;
}

async function openMenu(name: RegExp | string) {
  fireEvent.click(await screen.findByRole("button", { name }));
  return screen.findByRole("menu");
}

describe("ViewsMenu", () => {
  it("lists my views and shared views, and opens one", async () => {
    mockAPI(views);
    const onNavigate = renderMenu({});
    const menu = await openMenu("Views");
    const groups = within(menu).getAllByRole("group");
    expect(groups[0]).toHaveTextContent("My views");
    expect(groups[0]).toHaveTextContent("Top talkers");
    expect(groups[0]).toHaveTextContent("OfficeShared with everyone");
    expect(groups[1]).toHaveTextContent("Shared");
    expect(groups[1]).toHaveTextContent("Guest Wi-FiBy Bob B");

    fireEvent.click(within(menu).getByText("Guest Wi-Fi"));
    expect(onNavigate).toHaveBeenCalledWith({ r: "7d", view: 3 });
  });

  it("shows the loaded view and whether it has changed", async () => {
    mockAPI(views);
    renderMenu({ r: "7d", view: 1 });
    expect(await screen.findByRole("button", { name: "Top talkers" })).toBeInTheDocument();
    cleanup();
    renderMenu({ r: "30d", view: 1 });
    expect(
      await screen.findByRole("button", { name: /^Top talkers.*unsaved changes/ }),
    ).toBeInTheDocument();
  });

  it("saves over a changed view", async () => {
    const calls = mockAPI(views);
    renderMenu({ r: "24h", n: 20, view: 1 });
    const menu = await openMenu(/^Top talkers.*unsaved changes/);
    fireEvent.click(within(menu).getByText("Save “Top talkers”"));
    await waitFor(() =>
      expect(calls).toEqual([
        {
          path: "/api/saved-views/1",
          method: "PATCH",
          body: {
            state: {
              version: 1,
              search: { r: "24h", g: "direction", m: "bps", c: "area", n: 20 },
            },
          },
        },
      ]),
    );
  });

  it("saves as a new view and loads it", async () => {
    const created = view(9, "Busy hosts", { shared: true });
    const calls = mockAPI(views, () => Response.json(created, { status: 201 }));
    const onNavigate = renderMenu({ f: "service = https", view: 3 });
    const menu = await openMenu(/^Guest Wi-Fi.*unsaved changes/);
    // Others' views can be opened and copied, not changed.
    expect(within(menu).queryByText(/Rename/)).toBeNull();
    expect(within(menu).queryByText(/^Save “/)).toBeNull();
    fireEvent.click(within(menu).getByText("Save as new view…"));

    fireEvent.change(await screen.findByLabelText("Name"), { target: { value: "Busy hosts" } });
    fireEvent.click(screen.getByLabelText("Share with everyone"));
    fireEvent.click(screen.getByRole("button", { name: "Save" }));

    await waitFor(() =>
      expect(onNavigate).toHaveBeenCalledWith({ f: "service = https", view: 9 }, true),
    );
    expect(calls).toEqual([
      {
        path: "/api/saved-views",
        method: "POST",
        body: {
          name: "Busy hosts",
          shared: true,
          state: {
            version: 1,
            search: { f: "service = https", r: "1h", g: "direction", m: "bps", c: "area", n: 10 },
          },
        },
      },
    ]);
  });

  it("shows the server's error when a name is taken", async () => {
    mockAPI(views, () =>
      Response.json({ error: 'a saved view named "Office" already exists' }, { status: 409 }),
    );
    renderMenu({});
    const menu = await openMenu("Views");
    fireEvent.click(within(menu).getByText("Save view…"));
    fireEvent.change(await screen.findByLabelText("Name"), { target: { value: "office" } });
    fireEvent.click(screen.getByRole("button", { name: "Save" }));
    expect(await screen.findByRole("alert")).toHaveTextContent("already exists");
  });

  it("renames and shares the loaded view", async () => {
    const calls = mockAPI(views);
    renderMenu({ r: "7d", view: 1 });
    let menu = await openMenu("Top talkers");
    fireEvent.click(within(menu).getByText("Rename…"));
    const name = await screen.findByLabelText("Name");
    expect(name).toHaveValue("Top talkers");
    fireEvent.change(name, { target: { value: "Top hosts" } });
    fireEvent.click(screen.getByRole("button", { name: "Rename" }));
    await waitFor(() =>
      expect(calls).toEqual([
        { path: "/api/saved-views/1", method: "PATCH", body: { name: "Top hosts" } },
      ]),
    );
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());

    menu = await openMenu("Top talkers");
    fireEvent.click(within(menu).getByText("Share with everyone"));
    await waitFor(() =>
      expect(calls[1]).toEqual({
        path: "/api/saved-views/1",
        method: "PATCH",
        body: { shared: true },
      }),
    );
  });

  it("lets an admin change but not unshare another user's shared view", async () => {
    mockAPI([view(3, "Guest Wi-Fi", { owner_id: 2, shared: true, mine: false, can_edit: true })]);
    renderMenu({ r: "7d", view: 3 });
    const menu = await openMenu("Guest Wi-Fi");
    expect(within(menu).getByText("Rename…")).toBeInTheDocument();
    expect(within(menu).getByText("Delete…")).toBeInTheDocument();
    expect(within(menu).queryByText("Stop sharing")).toBeNull();
  });

  it("drops the ID of a view that isn't in the list", async () => {
    mockAPI(views);
    const onNavigate = renderMenu({ r: "7d", view: 42 });
    await waitFor(() => expect(onNavigate).toHaveBeenCalledWith({ r: "7d" }, true));
  });

  it("deletes the loaded view after confirming", async () => {
    const calls = mockAPI(views, () => new Response(null, { status: 204 }));
    const onNavigate = renderMenu({ r: "7d", view: 2 });
    const menu = await openMenu("Office");
    expect(within(menu).getByText("Stop sharing")).toBeInTheDocument();
    fireEvent.click(within(menu).getByText("Delete…"));
    const dialog = await screen.findByRole("dialog");
    expect(dialog).toHaveTextContent("Everyone loses this shared view");
    expect(calls).toEqual([]);
    fireEvent.click(within(dialog).getByRole("button", { name: "Delete view" }));
    await waitFor(() => expect(onNavigate).toHaveBeenCalledWith({ r: "7d" }, true));
    expect(calls).toEqual([{ path: "/api/saved-views/2", method: "DELETE", body: undefined }]);
  });
});
