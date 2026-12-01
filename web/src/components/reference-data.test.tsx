import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { render, screen } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";
import {
  GeoAttribution,
  geoSourcesInUse,
  ReferenceDataAttribution,
} from "@/components/geo-attribution";
import { InternetRequiredNotice } from "@/components/internet-required-notice";
import { ReferenceDataNotice } from "@/components/reference-data-notice";
import type { ReferenceDataset } from "@/lib/api";

afterEach(() => {
  vi.unstubAllGlobals();
});

function dataset(overrides: Partial<ReferenceDataset>): ReferenceDataset {
  return {
    name: "asn",
    sourceId: "dbip-lite",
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

describe("GeoAttribution", () => {
  it("links to DB-IP", () => {
    render(<GeoAttribution sources={["dbip-lite"]} />);
    const link = screen.getByRole("link", { name: "IP Geolocation by DB-IP" });
    expect(link).toHaveAttribute("href", "https://db-ip.com");
    expect(link).toHaveAttribute("rel", "noopener noreferrer");
  });

  it("credits MaxMind with its notice", () => {
    const { container } = render(<GeoAttribution sources={["maxmind-geolite"]} />);
    expect(container).toHaveTextContent(
      "This product includes GeoLite Data created by MaxMind, available from https://www.maxmind.com.",
    );
    expect(screen.getByRole("link", { name: "https://www.maxmind.com" })).toHaveAttribute(
      "href",
      "https://www.maxmind.com",
    );
  });

  it("links to IPinfo", () => {
    const { container } = render(<GeoAttribution sources={["ipinfo-lite"]} />);
    expect(container).toHaveTextContent("IP address data powered by IPinfo");
    expect(screen.getByRole("link", { name: "IPinfo" })).toHaveAttribute(
      "href",
      "https://ipinfo.io",
    );
  });

  it("credits both IP2Location databases", () => {
    const { container } = render(<GeoAttribution sources={["ip2location-lite"]} />);
    expect(container).toHaveTextContent(
      "Eddymeter uses the IP2Location LITE database for IP geolocation. Eddymeter uses the IP2Location ASN LITE database for autonomous system lookup.",
    );
    for (const name of ["IP geolocation", "autonomous system lookup"]) {
      expect(screen.getByRole("link", { name })).toHaveAttribute(
        "href",
        "https://www.ip2location.com",
      );
    }
  });

  it("shows nothing for unknown sources", () => {
    const { container } = render(<GeoAttribution sources={["iana", "other"]} />);
    expect(container).toBeEmptyDOMElement();
  });
});

describe("geoSourcesInUse", () => {
  it("lists the sources of loaded AS and country data", () => {
    expect(
      geoSourcesInUse({
        checking: false,
        geoSource: "ipinfo-lite",
        datasets: [
          dataset({ loaded: true }),
          dataset({ name: "country", loaded: true }),
          dataset({ name: "iana", sourceId: "iana", loaded: true }),
        ],
      }),
    ).toEqual(["dbip-lite"]);
  });

  it("falls back to the configured source when nothing is loaded", () => {
    expect(
      geoSourcesInUse({ checking: false, geoSource: "maxmind-geolite", datasets: [dataset({})] }),
    ).toEqual(["maxmind-geolite"]);
    expect(geoSourcesInUse(undefined)).toEqual([]);
  });
});

describe("ReferenceDataAttribution", () => {
  it("credits the source of the data in use", async () => {
    vi.stubGlobal(
      "fetch",
      vi.fn(async () =>
        Response.json({
          checking: false,
          geoSource: "maxmind-geolite",
          datasets: [dataset({ sourceId: "ipinfo-lite", loaded: true })],
        }),
      ),
    );
    renderWithQuery(<ReferenceDataAttribution />);
    expect(await screen.findByRole("link", { name: "IPinfo" })).toBeInTheDocument();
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
