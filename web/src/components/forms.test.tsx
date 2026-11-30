import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { fireEvent, render, screen, waitFor } from "@testing-library/react";
import type * as React from "react";
import { afterEach, describe, expect, it, vi } from "vitest";
import { LoginForm } from "./login-form";
import { SetupForm } from "./setup-form";

afterEach(() => {
  vi.unstubAllGlobals();
});

function renderWithQuery(ui: React.ReactElement) {
  const client = new QueryClient({ defaultOptions: { mutations: { retry: false } } });
  return render(<QueryClientProvider client={client}>{ui}</QueryClientProvider>);
}

function type(label: string, value: string) {
  fireEvent.change(screen.getByLabelText(label), { target: { value } });
}

const admin = { id: 1, username: "admin", display_name: "", role: "admin" };

describe("LoginForm", () => {
  it("signs in and reports the user", async () => {
    const fetchMock = vi.fn(async () => Response.json(admin));
    vi.stubGlobal("fetch", fetchMock);
    const onSignedIn = vi.fn();
    renderWithQuery(<LoginForm onSignedIn={onSignedIn} />);

    type("Username", "admin");
    type("Password", "correct horse battery");
    fireEvent.click(screen.getByRole("button", { name: "Sign in" }));

    await waitFor(() => expect(onSignedIn).toHaveBeenCalled());
    expect(onSignedIn.mock.calls[0]?.[0]).toEqual(admin);
    const [path, init] = fetchMock.mock.calls[0] as unknown as [string, RequestInit];
    expect(path).toBe("/api/auth/login");
    expect(JSON.parse(init.body as string)).toEqual({
      username: "admin",
      password: "correct horse battery",
    });
  });

  it("shows the server's error", async () => {
    vi.stubGlobal(
      "fetch",
      vi.fn(async () => Response.json({ error: "invalid username or password" }, { status: 401 })),
    );
    const onSignedIn = vi.fn();
    renderWithQuery(<LoginForm onSignedIn={onSignedIn} />);

    type("Username", "admin");
    type("Password", "wrong");
    fireEvent.click(screen.getByRole("button", { name: "Sign in" }));

    expect(await screen.findByRole("alert")).toHaveTextContent("invalid username or password");
    expect(onSignedIn).not.toHaveBeenCalled();
  });
});

describe("SetupForm", () => {
  it("checks the password before calling the server", async () => {
    const fetchMock = vi.fn();
    vi.stubGlobal("fetch", fetchMock);
    renderWithQuery(<SetupForm onCreated={vi.fn()} />);

    type("Username", "admin");
    type("Password", "long enough password");
    type("Confirm password", "different password");
    fireEvent.click(screen.getByRole("button", { name: "Create admin account" }));

    expect(await screen.findByRole("alert")).toHaveTextContent("Passwords do not match.");
    expect(fetchMock).not.toHaveBeenCalled();
  });

  it("creates the first admin", async () => {
    const fetchMock = vi.fn(async () => Response.json(admin, { status: 201 }));
    vi.stubGlobal("fetch", fetchMock);
    const onCreated = vi.fn();
    renderWithQuery(<SetupForm onCreated={onCreated} />);

    type("Username", "admin");
    type("Display name", "Site Admin");
    type("Password", "long enough password");
    type("Confirm password", "long enough password");
    fireEvent.click(screen.getByRole("button", { name: "Create admin account" }));

    await waitFor(() => expect(onCreated).toHaveBeenCalled());
    const [path, init] = fetchMock.mock.calls[0] as unknown as [string, RequestInit];
    expect(path).toBe("/api/setup/admin");
    expect(JSON.parse(init.body as string)).toEqual({
      username: "admin",
      display_name: "Site Admin",
      password: "long enough password",
    });
  });
});
