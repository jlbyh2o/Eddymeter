/** An error response from the Flowalyzer API. */
export class ApiError extends Error {
  readonly status: number;

  constructor(status: number, message: string) {
    super(message);
    this.name = "ApiError";
    this.status = status;
  }
}

/** Reports whether error means the session is missing or has expired. */
export function isUnauthorized(error: unknown): boolean {
  return error instanceof ApiError && error.status === 401;
}

interface RequestOptions {
  method?: "GET" | "POST" | "PATCH" | "PUT" | "DELETE";
  body?: unknown;
  signal?: AbortSignal;
}

/**
 * Calls the Flowalyzer API and returns the decoded JSON response, or
 * undefined for 204 No Content. Error responses throw an ApiError carrying
 * the server's message.
 */
export async function apiFetch<T>(path: string, options: RequestOptions = {}): Promise<T> {
  const { method = "GET", body, signal } = options;
  const headers: Record<string, string> = { Accept: "application/json" };
  if (body !== undefined) {
    headers["Content-Type"] = "application/json";
  }
  const response = await fetch(path, {
    method,
    headers,
    body: body === undefined ? undefined : JSON.stringify(body),
    signal,
    credentials: "same-origin",
  });

  if (!response.ok) {
    throw new ApiError(response.status, await errorMessage(response));
  }
  if (response.status === 204) {
    return undefined as T;
  }
  return (await response.json()) as T;
}

async function errorMessage(response: Response): Promise<string> {
  try {
    const body = (await response.json()) as { error?: unknown };
    if (typeof body.error === "string" && body.error !== "") {
      return body.error;
    }
  } catch {
    // Not JSON; fall through to the generic message.
  }
  return `Request failed: HTTP ${response.status}`;
}

export interface Health {
  status: string;
  version: string;
}

/** Fetches the service health from the Go API. */
export async function fetchHealth(signal?: AbortSignal): Promise<Health> {
  const response = await fetch("/api/health", { signal });
  if (!response.ok) {
    throw new Error(`Health check failed: HTTP ${response.status}`);
  }
  return (await response.json()) as Health;
}

/** The status of one reference dataset, such as the AS or country database. */
export interface ReferenceDataset {
  name: "dbip-asn" | "dbip-country" | "iana";
  description: string;
  source: string;
  version: string;
  loaded: boolean;
  state: "pending" | "ok" | "offline" | "error";
  message?: string;
  updatedAt?: string;
  checkedAt?: string;
}

export interface ReferenceData {
  datasets: ReferenceDataset[];
}

/** Fetches the status of the reference datasets. */
export async function fetchReferenceData(signal?: AbortSignal): Promise<ReferenceData> {
  const response = await fetch("/api/reference-data", { signal });
  if (!response.ok) {
    throw new Error(`Reference data status failed: HTTP ${response.status}`);
  }
  return (await response.json()) as ReferenceData;
}

/**
 * Reports whether AS or country lookups are unavailable because their data
 * could not be downloaded. Besides a missing connection, this covers
 * failures such as a proxy or firewall rejecting the download.
 */
export function geoDataOffline(data: ReferenceData): boolean {
  return data.datasets.some(
    (d) =>
      d.name.startsWith("dbip-") && !d.loaded && (d.state === "offline" || d.state === "error"),
  );
}
