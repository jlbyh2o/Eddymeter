import { useQuery } from "@tanstack/react-query";
import { cn } from "cn";
import type * as React from "react";
import { fetchReferenceData, type ReferenceData } from "@/lib/api";
import { referenceDataQueryKey } from "@/lib/settings";

function ExternalLink({ href, children }: { href: string; children: React.ReactNode }) {
  return (
    <a
      href={href}
      target="_blank"
      rel="noopener noreferrer"
      className="underline-offset-4 hover:underline"
    >
      {children}
    </a>
  );
}

/**
 * The credit each AS and country source requires wherever its results are
 * shown, by source ID. DB-IP Lite (CC BY 4.0) asks for a link to db-ip.com,
 * MaxMind's GeoLite license for this notice, IPinfo Lite (CC BY-SA 4.0) for
 * a link to ipinfo.io, and IP2Location LITE (CC BY-SA 4.0) for a credit for
 * each of its two databases with a link to ip2location.com.
 */
const attributions: Record<string, React.ReactNode> = {
  "dbip-lite": <ExternalLink href="https://db-ip.com">IP Geolocation by DB-IP</ExternalLink>,
  "maxmind-geolite": (
    <>
      This product includes GeoLite Data created by MaxMind, available from{" "}
      <ExternalLink href="https://www.maxmind.com">https://www.maxmind.com</ExternalLink>.
    </>
  ),
  "ipinfo-lite": (
    <>
      IP address data powered by <ExternalLink href="https://ipinfo.io">IPinfo</ExternalLink>
    </>
  ),
  "ip2location-lite": (
    <>
      Eddymeter uses the IP2Location LITE database for{" "}
      <ExternalLink href="https://www.ip2location.com">IP geolocation</ExternalLink>. Eddymeter uses
      the IP2Location ASN LITE database for{" "}
      <ExternalLink href="https://www.ip2location.com">autonomous system lookup</ExternalLink>.
    </>
  ),
};

/**
 * Returns the IDs of the AS and country sources whose data is in use or,
 * if none is loaded yet, the configured source.
 */
export function geoSourcesInUse(data: ReferenceData | undefined): string[] {
  if (!data) {
    return [];
  }
  const inUse = data.datasets
    .filter((d) => d.name !== "iana" && d.loaded && d.sourceId)
    .map((d) => d.sourceId);
  if (inUse.length === 0 && data.geoSource) {
    inUse.push(data.geoSource);
  }
  return [...new Set(inUse)];
}

/** Credits the given AS and country sources, one line each. */
export function GeoAttribution({
  sources,
  className,
  ...props
}: { sources: string[] } & React.ComponentProps<"div">) {
  const known = sources.filter((id) => attributions[id]);
  if (known.length === 0) {
    return null;
  }
  return (
    <div className={cn("grid gap-1 text-xs text-muted-foreground", className)} {...props}>
      {known.map((id) => (
        <p key={id}>{attributions[id]}</p>
      ))}
    </div>
  );
}

/** Credits the sources of the AS and country data in use. */
export function ReferenceDataAttribution(props: React.ComponentProps<"div">) {
  const status = useQuery({
    queryKey: referenceDataQueryKey,
    queryFn: ({ signal }) => fetchReferenceData(signal),
    staleTime: 5 * 60_000,
  });
  return <GeoAttribution sources={geoSourcesInUse(status.data)} {...props} />;
}
