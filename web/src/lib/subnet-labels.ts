import { queryOptions } from "@tanstack/react-query";
import { apiFetch } from "./api";

/** A named group of networks, such as "Accounting" for 10.0.20.0/24. */
export interface SubnetLabel {
  id: number;
  name: string;
  description: string;
  /**
   * Whether the label's networks are internal. Devices that derive direction
   * from addresses count an address in an internal network as an internal
   * host, and one in a network that isn't as a remote host, even if private.
   */
  internal: boolean;
  /** Normalized networks, IPv4 first. */
  cidrs: string[];
  created_at: string;
  updated_at: string;
}

/** A label network that contains an address. */
export interface SubnetMatch {
  label_id: number;
  name: string;
  cidr: string;
}

export interface SubnetLookup {
  address: string;
  /** Most specific first; the first is the address's label. */
  matches: SubnetMatch[];
}

export interface SubnetLabelInput {
  name: string;
  description: string;
  internal: boolean;
  cidrs: string[];
}

export const subnetLabelsQueryOptions = queryOptions({
  queryKey: ["subnet-labels"] as const,
  queryFn: async ({ signal }) =>
    (await apiFetch<{ labels: SubnetLabel[] }>("/api/subnet-labels", { signal })).labels,
});

export function createSubnetLabel(label: SubnetLabelInput): Promise<SubnetLabel> {
  return apiFetch<SubnetLabel>("/api/subnet-labels", { method: "POST", body: label });
}

export function updateSubnetLabel(
  id: number,
  update: Partial<SubnetLabelInput>,
): Promise<SubnetLabel> {
  return apiFetch<SubnetLabel>(`/api/subnet-labels/${id}`, { method: "PATCH", body: update });
}

export function deleteSubnetLabel(id: number): Promise<void> {
  return apiFetch<void>(`/api/subnet-labels/${id}`, { method: "DELETE" });
}

export function lookupSubnet(address: string, signal?: AbortSignal): Promise<SubnetLookup> {
  return apiFetch<SubnetLookup>(
    `/api/subnet-lookup?address=${encodeURIComponent(address.trim())}`,
    { signal },
  );
}

/**
 * Query options for looking up an address. The key sits under the labels
 * key, so invalidating the labels after a change refreshes lookups too.
 */
export function subnetLookupQueryOptions(address: string) {
  return queryOptions({
    queryKey: [...subnetLabelsQueryOptions.queryKey, "lookup", address] as const,
    queryFn: ({ signal }) => lookupSubnet(address, signal),
  });
}

/**
 * Splits text typed into the networks box into separate networks. Networks
 * may be separated by line breaks, spaces, commas, or semicolons. Blank
 * entries and repeats are dropped; the server validates the rest.
 */
export function parseNetworkList(text: string): string[] {
  const seen = new Set<string>();
  for (const part of text.split(/[\s,;]+/)) {
    if (part !== "") {
      seen.add(part);
    }
  }
  return [...seen];
}

/** Formats networks for the networks box, one per line. */
export function formatNetworkList(cidrs: string[]): string {
  return cidrs.join("\n");
}

/**
 * Returns the labels whose name, description, or networks contain query,
 * ignoring letter case.
 */
export function filterSubnetLabels(labels: SubnetLabel[], query: string): SubnetLabel[] {
  const q = query.trim().toLowerCase();
  if (q === "") {
    return labels;
  }
  return labels.filter(
    (label) =>
      label.name.toLowerCase().includes(q) ||
      label.description.toLowerCase().includes(q) ||
      label.cidrs.some((cidr) => cidr.toLowerCase().includes(q)),
  );
}
