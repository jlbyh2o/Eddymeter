import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import {
  createMemoryHistory,
  createRootRoute,
  createRouter,
  RouterProvider,
} from "@tanstack/react-router";
import { render, screen } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";
import type { TLSCertificateInfo } from "@/lib/tls-certificate";
import { TLSCertificateBanner } from "./tls-certificate-banner";

afterEach(() => {
  vi.unstubAllGlobals();
});

function info(overrides: Partial<TLSCertificateInfo>): TLSCertificateInfo {
  return {
    subject: "CN=flows.example.com",
    issuer: "CN=Example CA",
    dns_names: ["flows.example.com"],
    ip_addresses: [],
    not_before: "2026-01-01T00:00:00Z",
    not_after: "2026-12-15T00:00:00Z",
    fingerprint_sha256: "AA:BB",
    chain_length: 2,
    self_signed: false,
    expires_soon: false,
    expired: false,
    ...overrides,
  };
}

async function renderBanner(certificate: TLSCertificateInfo) {
  vi.stubGlobal(
    "fetch",
    vi.fn(async () =>
      Response.json({
        certificate,
        warnings: [],
        limits: { max_certificate_bytes: 32768, max_private_key_bytes: 16384 },
      }),
    ),
  );
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  const router = createRouter({
    routeTree: createRootRoute({ component: TLSCertificateBanner }),
    history: createMemoryHistory({ initialEntries: ["/"] }),
  });
  render(
    <QueryClientProvider client={client}>
      <RouterProvider router={router} />
    </QueryClientProvider>,
  );
  // Let the query settle.
  await vi.waitFor(() => expect(client.isFetching()).toBe(0));
}

describe("TLSCertificateBanner", () => {
  it("warns when an uploaded certificate expires soon", async () => {
    await renderBanner(info({ expires_soon: true }));
    expect(
      await screen.findByText("The web interface's TLS certificate expires soon."),
    ).toBeInTheDocument();
    expect(screen.getByText(/Upload a renewed certificate before then/)).toBeInTheDocument();
    expect(screen.getByRole("link", { name: "Replace the certificate" })).toHaveAttribute(
      "href",
      "/settings#tls-certificate",
    );
  });

  it("warns when the certificate has expired", async () => {
    await renderBanner(info({ expires_soon: true, expired: true, self_signed: true }));
    expect(
      await screen.findByText("The web interface's TLS certificate has expired."),
    ).toBeInTheDocument();
  });

  it("stays hidden otherwise", async () => {
    await renderBanner(info({}));
    expect(screen.queryByRole("alert")).not.toBeInTheDocument();
  });

  it("stays hidden for a self-signed certificate, which renews itself", async () => {
    await renderBanner(info({ self_signed: true, expires_soon: true }));
    expect(screen.queryByRole("alert")).not.toBeInTheDocument();
  });
});
