import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { fireEvent, render, screen, waitFor } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";
import type { User } from "@/lib/auth";
import { DISMISSED_UPDATE_KEY, type UpdateStatus } from "@/lib/updates";
import { UpdateNotice } from "./update-notice";

afterEach(() => {
  vi.unstubAllGlobals();
  localStorage.clear();
});

const admin: User = {
  id: 1,
  username: "admin",
  display_name: "Admin",
  role: "admin",
  created_at: "2026-01-01T00:00:00Z",
  last_login_at: null,
  two_factor_enabled: false,
};

function status(version = "1.3.0", overrides: Partial<UpdateStatus> = {}): UpdateStatus {
  return {
    enabled: true,
    current_version: "1.2.3",
    development_build: false,
    update_available: true,
    latest_release: {
      version,
      tag: `v${version}`,
      url: `https://github.com/jlbyh2o/Flowalyzer/releases/tag/v${version}`,
      published_at: "2026-11-20T15:04:05Z",
    },
    checked_at: "2026-11-30T12:00:00Z",
    ...overrides,
  };
}

function renderNotice(user: User, response: () => Response) {
  const fetchMock = vi.fn(async () => response());
  vi.stubGlobal("fetch", fetchMock);
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  const view = render(
    <QueryClientProvider client={client}>
      <UpdateNotice user={user} />
    </QueryClientProvider>,
  );
  return { fetchMock, client, ...view };
}

describe("UpdateNotice", () => {
  it("tells admins about a new release and how to upgrade", async () => {
    renderNotice(admin, () => Response.json(status()));
    const notice = await screen.findByRole("region", { name: "Update available" });
    expect(notice).toHaveTextContent("Flowalyzer 1.3.0 is available (you have 1.2.3)");
    expect(screen.getByRole("link", { name: /Release notes/ })).toHaveAttribute(
      "href",
      "https://github.com/jlbyh2o/Flowalyzer/releases/tag/v1.3.0",
    );
    expect(notice).toHaveTextContent("docker compose pull && docker compose up -d");
  });

  it("stays dismissed in this browser until a newer release", async () => {
    const first = renderNotice(admin, () => Response.json(status()));
    fireEvent.click(await screen.findByRole("button", { name: "Dismiss" }));
    expect(screen.queryByRole("region", { name: "Update available" })).not.toBeInTheDocument();
    expect(localStorage.getItem(DISMISSED_UPDATE_KEY)).toBe("1.3.0");
    first.unmount();

    // Still dismissed after a reload.
    const second = renderNotice(admin, () => Response.json(status()));
    await waitFor(() => expect(second.fetchMock).toHaveBeenCalled());
    await new Promise((resolve) => setTimeout(resolve, 10));
    expect(screen.queryByRole("region", { name: "Update available" })).not.toBeInTheDocument();
    second.unmount();

    // A newer release shows it again.
    renderNotice(admin, () => Response.json(status("1.4.0")));
    expect(await screen.findByRole("region", { name: "Update available" })).toHaveTextContent(
      "Flowalyzer 1.4.0 is available",
    );
  });

  it("shows nothing to viewers and asks nothing", async () => {
    const { fetchMock } = renderNotice({ ...admin, role: "viewer" }, () => Response.json(status()));
    await new Promise((resolve) => setTimeout(resolve, 10));
    expect(fetchMock).not.toHaveBeenCalled();
    expect(screen.queryByRole("region", { name: "Update available" })).not.toBeInTheDocument();
  });

  it("shows nothing when up to date, turned off, or the server can't say", async () => {
    for (const response of [
      () => Response.json(status("1.2.3", { update_available: false })),
      () => Response.json(status("1.3.0", { enabled: false, update_available: false })),
      () => Response.json({ error: "internal error" }, { status: 500 }),
    ]) {
      const { fetchMock, unmount } = renderNotice(admin, response);
      await waitFor(() => expect(fetchMock).toHaveBeenCalled());
      await new Promise((resolve) => setTimeout(resolve, 10));
      expect(screen.queryByRole("region", { name: "Update available" })).not.toBeInTheDocument();
      expect(screen.queryByRole("alert")).not.toBeInTheDocument();
      unmount();
    }
  });
});
