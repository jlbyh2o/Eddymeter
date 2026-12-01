import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";
import type { TLSCertificateInfo, TLSCertificateResponse } from "@/lib/tls-certificate";
import { TLSCertificateSettings } from "./tls-certificate-settings";

afterEach(() => {
  vi.unstubAllGlobals();
});

const fingerprint = Array.from({ length: 32 }, (_, i) =>
  i.toString(16).padStart(2, "0").toUpperCase(),
).join(":");

function certificate(overrides: Partial<TLSCertificateInfo> = {}): TLSCertificateResponse {
  return {
    certificate: {
      subject: "CN=flowalyzer,O=Flowalyzer self-signed",
      issuer: "CN=flowalyzer,O=Flowalyzer self-signed",
      dns_names: ["flowalyzer", "localhost"],
      ip_addresses: ["192.0.2.5", "::1"],
      not_before: "2026-06-01T12:00:00Z",
      not_after: "2027-07-03T12:00:00Z",
      fingerprint_sha256: fingerprint,
      chain_length: 1,
      self_signed: true,
      expires_soon: false,
      expired: false,
      ...overrides,
    },
    warnings: [],
    limits: { max_certificate_bytes: 32768, max_private_key_bytes: 16384 },
  };
}

const uploaded = certificate({
  subject: "CN=flows.example.com",
  issuer: "CN=Example Intermediate CA",
  dns_names: ["flows.example.com"],
  ip_addresses: [],
  chain_length: 2,
  self_signed: false,
});

/**
 * Stubs fetch: GET returns current; other requests return what respond
 * gives them.
 */
function stubFetch(
  current: TLSCertificateResponse,
  respond: (method: string, path: string, body: unknown) => Response = () => Response.json(current),
) {
  const fetchMock = vi.fn(async (path: string, init?: RequestInit) => {
    const method = init?.method ?? "GET";
    if (method === "GET") {
      return Response.json(current);
    }
    return respond(method, path, init?.body ? JSON.parse(init.body as string) : null);
  });
  vi.stubGlobal("fetch", fetchMock);
  return fetchMock;
}

function renderSettings(canEdit: boolean) {
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false }, mutations: { retry: false } },
  });
  render(
    <QueryClientProvider client={client}>
      <TLSCertificateSettings canEdit={canEdit} />
    </QueryClientProvider>,
  );
}

describe("TLSCertificateSettings", () => {
  it("shows the certificate's details", async () => {
    stubFetch(certificate());
    renderSettings(false);

    expect(await screen.findByText("Self-signed")).toBeInTheDocument();
    expect(screen.getAllByText("CN=flowalyzer,O=Flowalyzer self-signed")).toHaveLength(2);
    expect(screen.getByText("flowalyzer, localhost, 192.0.2.5, ::1")).toBeInTheDocument();
    expect(screen.getByText(fingerprint)).toBeInTheDocument();
    expect(screen.getByText("SHA-256 fingerprint")).toBeInTheDocument();
    // Viewers can't change it.
    expect(screen.queryByRole("form", { name: "Upload a certificate" })).not.toBeInTheDocument();
    expect(screen.queryByRole("button", { name: /Revert/ })).not.toBeInTheDocument();
  });

  it("shows an uploaded certificate with its chain and warnings", async () => {
    stubFetch({
      ...uploaded,
      warnings: ["The certificate doesn't cover 192.0.2.5, the address you're using now."],
      certificate: { ...uploaded.certificate, expires_soon: true },
    });
    renderSettings(true);

    expect(await screen.findByText("Uploaded")).toBeInTheDocument();
    expect(screen.getByText("with 1 intermediate certificate")).toBeInTheDocument();
    expect(screen.getByText("CN=Example Intermediate CA")).toBeInTheDocument();
    expect(screen.getByText(/doesn't cover 192\.0\.2\.5/)).toBeInTheDocument();
    expect(screen.getByText(/TLS certificate expires soon/)).toBeInTheDocument();
  });

  it("shows why an uploaded certificate isn't being served", async () => {
    stubFetch(certificate({ problem: "The uploaded certificate cannot be used: bad key." }));
    renderSettings(true);
    expect(
      await screen.findByText("The uploaded certificate cannot be used: bad key."),
    ).toBeInTheDocument();
    // The message suggests reverting, so the button is there.
    expect(
      screen.getByRole("button", { name: "Revert to a self-signed certificate" }),
    ).toBeInTheDocument();
  });

  it("uploads a certificate and key", async () => {
    const fetchMock = stubFetch(certificate(), () => Response.json(uploaded));
    renderSettings(true);

    const form = await screen.findByRole("form", { name: "Upload a certificate" });
    fireEvent.change(within(form).getByLabelText("Certificate (PEM)"), {
      target: { value: "-----BEGIN CERTIFICATE-----\nabc\n-----END CERTIFICATE-----\n" },
    });
    fireEvent.change(within(form).getByLabelText("Private key (PEM)"), {
      target: { value: "-----BEGIN PRIVATE KEY-----\nxyz\n-----END PRIVATE KEY-----\n" },
    });
    fireEvent.click(within(form).getByRole("button", { name: "Upload and apply" }));

    expect(await screen.findByText(/Certificate applied/)).toBeInTheDocument();
    const put = fetchMock.mock.calls.find(([, init]) => init?.method === "PUT");
    expect(put?.[0]).toBe("/api/tls-certificate");
    expect(JSON.parse(put?.[1]?.body as string)).toEqual({
      certificate: "-----BEGIN CERTIFICATE-----\nabc\n-----END CERTIFICATE-----\n",
      private_key: "-----BEGIN PRIVATE KEY-----\nxyz\n-----END PRIVATE KEY-----\n",
    });
    expect(screen.getByText("Uploaded")).toBeInTheDocument();
    expect(within(form).getByLabelText("Certificate (PEM)")).toHaveValue("");
  });

  it("checks the fields before sending them", async () => {
    const fetchMock = stubFetch(certificate());
    renderSettings(true);

    const form = await screen.findByRole("form", { name: "Upload a certificate" });
    fireEvent.change(within(form).getByLabelText("Private key (PEM)"), {
      target: { value: "x".repeat(16385) },
    });
    fireEvent.click(within(form).getByRole("button", { name: "Upload and apply" }));

    expect(
      await screen.findByText("Paste the certificate, or load it from a file."),
    ).toBeInTheDocument();
    expect(screen.getByText(/private key is too large; the limit is 16 KiB/)).toBeInTheDocument();
    expect(within(form).getByLabelText("Certificate (PEM)")).toHaveAttribute(
      "aria-invalid",
      "true",
    );
    expect(fetchMock.mock.calls.some(([, init]) => init?.method === "PUT")).toBe(false);
  });

  it("shows the server's message under the field", async () => {
    const message = "The private key doesn't match the certificate.";
    stubFetch(certificate(), () =>
      Response.json({ error: message, fields: { private_key: message } }, { status: 400 }),
    );
    renderSettings(true);

    const form = await screen.findByRole("form", { name: "Upload a certificate" });
    fireEvent.change(within(form).getByLabelText("Certificate (PEM)"), {
      target: { value: "cert" },
    });
    fireEvent.change(within(form).getByLabelText("Private key (PEM)"), {
      target: { value: "key" },
    });
    fireEvent.click(within(form).getByRole("button", { name: "Upload and apply" }));

    expect(await screen.findByText(message)).toHaveAttribute("id", "tls-upload-private-key-error");
    // The entered text stays so it can be fixed.
    expect(within(form).getByLabelText("Certificate (PEM)")).toHaveValue("cert");
  });

  it("reverts to a self-signed certificate after confirming", async () => {
    const fetchMock = stubFetch(uploaded, () => Response.json(certificate()));
    renderSettings(true);

    fireEvent.click(
      await screen.findByRole("button", { name: "Revert to a self-signed certificate" }),
    );
    const dialog = await screen.findByRole("dialog");
    fireEvent.click(within(dialog).getByRole("button", { name: "Revert" }));

    expect(await screen.findByText("Reverted to a self-signed certificate.")).toBeInTheDocument();
    expect(fetchMock).toHaveBeenCalledWith(
      "/api/tls-certificate/self-signed",
      expect.objectContaining({ method: "POST" }),
    );
    await waitFor(() => expect(screen.getByText("Self-signed")).toBeInTheDocument());
    expect(
      screen.queryByRole("button", { name: "Revert to a self-signed certificate" }),
    ).not.toBeInTheDocument();
  });
});
