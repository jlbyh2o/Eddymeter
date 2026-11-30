import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import {
  createMemoryHistory,
  createRootRoute,
  createRouter,
  RouterProvider,
} from "@tanstack/react-router";
import { fireEvent, render, screen, waitFor } from "@testing-library/react";
import type * as React from "react";
import { afterEach, describe, expect, it, vi } from "vitest";
import { LoginForm } from "@/components/login-form";
import { TwoFactorEnrollment } from "./enrollment";
import { TwoFactorPolicyCard } from "./policy-card";
import { TwoFactorCard } from "./two-factor-card";

afterEach(() => {
  vi.unstubAllGlobals();
});

function renderWithQuery(ui: React.ReactElement) {
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false }, mutations: { retry: false } },
  });
  render(<QueryClientProvider client={client}>{ui}</QueryClientProvider>);
  return client;
}

/** Renders ui inside a router, for components that link to other pages. */
function renderWithRouter(ui: React.ReactElement) {
  const router = createRouter({
    routeTree: createRootRoute({ component: () => ui }),
    history: createMemoryHistory({ initialEntries: ["/"] }),
  });
  return renderWithQuery(<RouterProvider router={router} />);
}

function type(label: string, value: string) {
  fireEvent.change(screen.getByLabelText(label), { target: { value } });
}

type Handler = (body: unknown) => Response;

/** A fetch mock that answers "METHOD /path" from handlers and records requests. */
function mockApi(handlers: Record<string, Handler>) {
  const calls: { route: string; body: unknown }[] = [];
  const fetchMock = vi.fn(async (path: string, init?: RequestInit) => {
    const route = `${init?.method ?? "GET"} ${path}`;
    const body = init?.body ? JSON.parse(init.body as string) : undefined;
    calls.push({ route, body });
    const handler = handlers[route];
    if (!handler) {
      return Response.json({ error: `unexpected ${route}` }, { status: 500 });
    }
    return handler(body);
  });
  vi.stubGlobal("fetch", fetchMock);
  return calls;
}

const me = {
  id: 1,
  username: "admin",
  display_name: "",
  role: "admin",
  created_at: "2026-11-30T12:00:00Z",
  last_login_at: null,
  two_factor_enabled: true,
  two_factor_enrollment_required: false,
};

const recoveryCodes = Array.from({ length: 10 }, (_, i) => `aaaa-bbbb-cccc-dd${i}a`);

describe("LoginForm with two-factor", () => {
  it("asks for a code after the password", async () => {
    const calls = mockApi({
      "POST /api/auth/login": () => Response.json({ two_factor_required: true }),
      "POST /api/auth/login/two-factor": () => Response.json(me),
    });
    const onSignedIn = vi.fn();
    renderWithQuery(<LoginForm onSignedIn={onSignedIn} />);

    type("Username", "admin");
    type("Password", "correct horse battery");
    fireEvent.click(screen.getByRole("button", { name: "Sign in" }));

    await screen.findByLabelText("Authentication code");
    type("Authentication code", "123 456");
    fireEvent.click(screen.getByRole("button", { name: "Verify" }));

    await waitFor(() => expect(onSignedIn).toHaveBeenCalled());
    expect(onSignedIn.mock.calls[0]?.[0]).toEqual(me);
    expect(calls[1]).toEqual({
      route: "POST /api/auth/login/two-factor",
      body: { code: "123456" },
    });
  });

  it("accepts a recovery code instead", async () => {
    const calls = mockApi({
      "POST /api/auth/login": () => Response.json({ two_factor_required: true }),
      "POST /api/auth/login/two-factor": () => Response.json(me),
    });
    const onSignedIn = vi.fn();
    renderWithQuery(<LoginForm onSignedIn={onSignedIn} />);

    type("Username", "admin");
    type("Password", "correct horse battery");
    fireEvent.click(screen.getByRole("button", { name: "Sign in" }));
    fireEvent.click(await screen.findByRole("button", { name: "Use a recovery code" }));
    type("Recovery code", "aaaa-bbbb-cccc-dddd");
    fireEvent.click(screen.getByRole("button", { name: "Verify" }));

    await waitFor(() => expect(onSignedIn).toHaveBeenCalled());
    expect(calls[1]?.body).toEqual({ recovery_code: "aaaa-bbbb-cccc-dddd" });
  });

  it("shows a wrong code and starts over when the attempt expired", async () => {
    let expired = false;
    mockApi({
      "POST /api/auth/login": () => Response.json({ two_factor_required: true }),
      "POST /api/auth/login/two-factor": () =>
        expired
          ? Response.json(
              { error: "the sign-in attempt expired; enter your password again" },
              { status: 401 },
            )
          : Response.json({ error: "invalid code" }, { status: 400 }),
    });
    renderWithQuery(<LoginForm onSignedIn={vi.fn()} />);

    type("Username", "admin");
    type("Password", "correct horse battery");
    fireEvent.click(screen.getByRole("button", { name: "Sign in" }));
    await screen.findByLabelText("Authentication code");
    type("Authentication code", "000000");
    fireEvent.click(screen.getByRole("button", { name: "Verify" }));
    expect(await screen.findByRole("alert")).toHaveTextContent("invalid code");

    expired = true;
    fireEvent.click(screen.getByRole("button", { name: "Verify" }));
    await waitFor(() =>
      expect(screen.getByRole("alert")).toHaveTextContent("the sign-in attempt expired"),
    );
    expect(screen.getByLabelText("Password")).toHaveValue("");
  });
});

describe("TwoFactorEnrollment", () => {
  it("shows the key and turns two-factor on with a code", async () => {
    const calls = mockApi({
      "POST /api/auth/two-factor/setup": () =>
        Response.json({
          secret: "JBSWY3DPEHPK3PXPJBSWY3DPEHPK3PXP",
          uri: "otpauth://totp/Flowalyzer:admin?secret=JBSWY3DPEHPK3PXPJBSWY3DPEHPK3PXP&issuer=Flowalyzer",
        }),
      "POST /api/auth/two-factor/enable": () => Response.json({ recovery_codes: recoveryCodes }),
    });
    const onEnabled = vi.fn();
    renderWithQuery(<TwoFactorEnrollment onEnabled={onEnabled} />);

    const qr = await screen.findByAltText("QR code for your authenticator app");
    expect(qr.getAttribute("src")).toMatch(/^data:image\/svg\+xml/);
    expect(screen.getByText("JBSW Y3DP EHPK 3PXP JBSW Y3DP EHPK 3PXP")).toBeInTheDocument();

    // An incomplete code is caught before calling the server.
    type("Your password", "correct horse battery");
    type("Code from the app", "12345");
    fireEvent.click(screen.getByRole("button", { name: "Turn on two-factor" }));
    expect(await screen.findByRole("alert")).toHaveTextContent("Enter the 6-digit code");

    type("Code from the app", "123 456");
    fireEvent.click(screen.getByRole("button", { name: "Turn on two-factor" }));
    await waitFor(() => expect(onEnabled).toHaveBeenCalled());
    expect(onEnabled.mock.calls[0]?.[0]).toEqual(recoveryCodes);
    expect(calls.filter((c) => c.route === "POST /api/auth/two-factor/setup")).toHaveLength(1);
    expect(calls.at(-1)).toEqual({
      route: "POST /api/auth/two-factor/enable",
      body: { password: "correct horse battery", code: "123456" },
    });
  });
});

describe("TwoFactorCard", () => {
  it("turns two-factor on and shows the recovery codes once", async () => {
    let enabled = false;
    mockApi({
      "GET /api/auth/two-factor": () =>
        Response.json({ enabled, recovery_codes_left: enabled ? 10 : 0, required: false }),
      "POST /api/auth/two-factor/setup": () =>
        Response.json({
          secret: "JBSWY3DPEHPK3PXP",
          uri: "otpauth://totp/x?secret=JBSWY3DPEHPK3PXP",
        }),
      "POST /api/auth/two-factor/enable": () => {
        enabled = true;
        return Response.json({ recovery_codes: recoveryCodes });
      },
    });
    renderWithQuery(<TwoFactorCard />);

    fireEvent.click(await screen.findByRole("button", { name: "Turn on two-factor" }));
    await screen.findByLabelText("Code from the app");
    type("Code from the app", "123456");
    type("Your password", "correct horse battery");
    fireEvent.click(screen.getByRole("button", { name: "Turn on two-factor" }));

    expect(await screen.findByText(/won't be shown again/)).toBeInTheDocument();
    expect(screen.getByText(/aaaa-bbbb-cccc-dd0a/)).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "Done" }));
    expect(await screen.findByText(/You have 10 unused recovery codes/)).toBeInTheDocument();
  });

  it("asks for the password before creating new recovery codes", async () => {
    const calls = mockApi({
      "GET /api/auth/two-factor": () =>
        Response.json({ enabled: true, recovery_codes_left: 3, required: false }),
      "POST /api/auth/two-factor/recovery-codes": () =>
        Response.json({ recovery_codes: recoveryCodes }),
    });
    renderWithQuery(<TwoFactorCard />);

    fireEvent.click(await screen.findByRole("button", { name: "New recovery codes…" }));
    type("Your password", "correct horse battery");
    fireEvent.click(screen.getByRole("button", { name: "Create new codes" }));

    expect(await screen.findByText(/won't be shown again/)).toBeInTheDocument();
    expect(calls.find((c) => c.route === "POST /api/auth/two-factor/recovery-codes")?.body).toEqual(
      { password: "correct horse battery" },
    );
  });

  it("turns two-factor off with the password", async () => {
    let enabled = true;
    const calls = mockApi({
      "GET /api/auth/two-factor": () =>
        Response.json({ enabled, recovery_codes_left: enabled ? 10 : 0, required: false }),
      "POST /api/auth/two-factor/disable": () => {
        enabled = false;
        return new Response(null, { status: 204 });
      },
    });
    renderWithQuery(<TwoFactorCard />);

    fireEvent.click(await screen.findByRole("button", { name: "Turn off…" }));
    type("Your password", "correct horse battery");
    fireEvent.click(screen.getByRole("button", { name: "Turn off" }));

    expect(await screen.findByText("Two-factor authentication is off.")).toBeInTheDocument();
    expect(calls.some((c) => c.route === "POST /api/auth/two-factor/disable")).toBe(true);
  });

  it("can't be turned off when an admin requires it", async () => {
    mockApi({
      "GET /api/auth/two-factor": () =>
        Response.json({ enabled: true, recovery_codes_left: 10, required: true }),
    });
    renderWithQuery(<TwoFactorCard />);

    expect(await screen.findByText(/requires two-factor for all users/)).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Turn off…" })).not.toBeInTheDocument();
  });
});

describe("TwoFactorPolicyCard", () => {
  it("requires two-factor for everyone", async () => {
    let required = false;
    const calls = mockApi({
      "GET /api/auth/two-factor": () =>
        Response.json({ enabled: true, recovery_codes_left: 10, required }),
      "PUT /api/auth/two-factor/policy": (body) => {
        required = (body as { required: boolean }).required;
        return Response.json({ required });
      },
    });
    renderWithRouter(<TwoFactorPolicyCard selfEnrolled />);

    const box = await screen.findByLabelText("Require two-factor for all users");
    await waitFor(() => expect(box).toBeEnabled());
    fireEvent.click(box);

    await waitFor(() => expect(box).toBeChecked());
    expect(calls.find((c) => c.route === "PUT /api/auth/two-factor/policy")?.body).toEqual({
      required: true,
    });
  });

  it("asks admins to set up two-factor themselves first", async () => {
    mockApi({
      "GET /api/auth/two-factor": () =>
        Response.json({ enabled: false, recovery_codes_left: 0, required: false }),
    });
    renderWithRouter(<TwoFactorPolicyCard selfEnrolled={false} />);

    expect(await screen.findByText(/turn on two-factor for your own account/)).toBeInTheDocument();
    expect(screen.getByLabelText("Require two-factor for all users")).toBeDisabled();
  });
});
