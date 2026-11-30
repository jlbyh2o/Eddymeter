import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { render, screen } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";
import { DbipAttribution } from "@/components/dbip-attribution";
import { InternetRequiredNotice } from "@/components/internet-required-notice";
import { ReferenceDataNotice } from "@/components/reference-data-notice";
import type { ReferenceDataset } from "@/lib/api";

afterEach(() => {
  vi.unstubAllGlobals();
});

function dataset(overrides: Partial<ReferenceDataset>): ReferenceDataset {
  return {
    name: "dbip-asn",
    description: "AS numbers and names",
    source: "DB-IP Lite",
    version: "",
    loaded: false,
    state: "pending",
    ...overrides,
  };
}

function renderWithQuery(ui: React.ReactNode) {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  return render(<QueryClientProvider client={client}>{ui}</QueryClientProvider>);
}

describe("DbipAttribution", () => {
  it("links to DB-IP", () => {
    render(<DbipAttribution />);
    const link = screen.getByRole("link", { name: "IP Geolocation by DB-IP" });
    expect(link).toHaveAttribute("href", "https://db-ip.com");
    expect(link).toHaveAttribute("rel", "noopener noreferrer");
  });
});

describe("InternetRequiredNotice", () => {
  it("says internet access is required and explains why", () => {
    render(<InternetRequiredNotice>Country lookups are unavailable.</InternetRequiredNotice>);
    expect(screen.getByRole("status")).toHaveTextContent(
      "Requires internet access. Country lookups are unavailable.",
    );
  });
});

describe("ReferenceDataNotice", () => {
  it("shows the notice when the IP databases cannot be downloaded", async () => {
    vi.stubGlobal(
      "fetch",
      vi.fn(async () =>
        Response.json({
          datasets: [
            dataset({ state: "offline" }),
            dataset({ name: "iana", loaded: true, state: "offline" }),
          ],
        }),
      ),
    );
    renderWithQuery(<ReferenceDataNotice />);
    expect(await screen.findByText("Requires internet access.")).toBeInTheDocument();
  });

  it("shows nothing when the databases are loaded", async () => {
    const fetchMock = vi.fn(async () =>
      Response.json({ datasets: [dataset({ loaded: true, state: "offline" })] }),
    );
    vi.stubGlobal("fetch", fetchMock);
    const { container } = renderWithQuery(<ReferenceDataNotice />);
    await vi.waitFor(() => expect(fetchMock).toHaveBeenCalled());
    expect(container).toBeEmptyDOMElement();
  });
});
