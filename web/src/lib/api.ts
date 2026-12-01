/** An error response from the Flowalyzer API. */
export class ApiError extends Error {
  readonly status: number;
  /** Messages for invalid fields, by field name, when the server sends them. */
  readonly fields: Record<string, string>;
  /** A machine-readable reason, such as "two_factor_enrollment_required". */
  readonly code: string;

  constructor(status: number, message: string, fields: Record<string, string> = {}, code = "") {
    super(message);
    this.name = "ApiError";
    this.status = status;
    this.fields = fields;
    this.code = code;
  }
}

/** Returns the server's message for one field of a failed request, if any. */
export function fieldError(error: unknown, field: string): string | undefined {
  return error instanceof ApiError ? error.fields[field] : undefined;
}

/** Reports whether error means the session is missing or has expired. */
export function isUnauthorized(error: unknown): boolean {
  return error instanceof ApiError && error.status === 401;
}

/**
 * Reports whether error means the user must turn on two-factor
 * authentication before doing anything else.
 */
export function isEnrollmentRequired(error: unknown): boolean {
  return (
    error instanceof ApiError &&
    error.status === 403 &&
    error.code === "two_factor_enrollment_required"
  );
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
    throw await responseError(response);
  }
  if (response.status === 204) {
    return undefined as T;
  }
  return (await response.json()) as T;
}

/** Returns the ApiError for a failed response, with the server's message. */
export async function responseError(response: Response): Promise<ApiError> {
  const { message, fields, code } = await errorBody(response);
  return new ApiError(response.status, message, fields, code);
}

async function errorBody(
  response: Response,
): Promise<{ message: string; fields: Record<string, string>; code: string }> {
  const fallback = `Request failed: HTTP ${response.status}`;
  try {
    const body = (await response.json()) as { error?: unknown; fields?: unknown; code?: unknown };
    const fields: Record<string, string> = {};
    if (body.fields && typeof body.fields === "object") {
      for (const [key, value] of Object.entries(body.fields)) {
        if (typeof value === "string") {
          fields[key] = value;
        }
      }
    }
    const message = typeof body.error === "string" && body.error !== "" ? body.error : fallback;
    const code = typeof body.code === "string" ? body.code : "";
    return { message, fields, code };
  } catch {
    // Not JSON; use the generic message.
    return { message: fallback, fields: {}, code: "" };
  }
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
  name: "asn" | "country" | "iana";
  description: string;
  /** Where the loaded data comes from or, if none is loaded, will come from. */
  source: string;
  /** The source's ID, such as "dbip-lite" or "iana". */
  sourceId: string;
  version: string;
  loaded: boolean;
  /** "rejected" means the source refused the configured key or token. */
  state: "pending" | "ok" | "offline" | "rejected" | "error";
  message?: string;
  updatedAt?: string;
  checkedAt?: string;
}

export interface ReferenceData {
  datasets: ReferenceDataset[];
  /** True while the server is checking for newer data. */
  checking: boolean;
  /** The configured AS and country source, such as "dbip-lite". */
  geoSource?: string;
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
export function geoDataOffline(data: Pick<ReferenceData, "datasets">): boolean {
  return data.datasets.some(
    (d) =>
      d.name !== "iana" &&
      !d.loaded &&
      (d.state === "offline" || d.state === "error" || d.state === "rejected"),
  );
}

/**
 * Reports whether the AS and country source refused the configured key or
 * token the last time it was checked.
 */
export function geoKeyRejected(data: Pick<ReferenceData, "datasets">): boolean {
  return data.datasets.some((d) => d.name !== "iana" && d.state === "rejected");
}
