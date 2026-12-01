import { queryOptions } from "@tanstack/react-query";
import { apiFetch } from "./api";

/** The certificate the web interface is served with. */
export interface TLSCertificateInfo {
  /** Distinguished names, such as "CN=flowalyzer.example,O=Example". */
  subject: string;
  issuer: string;
  dns_names: string[];
  ip_addresses: string[];
  not_before: string;
  not_after: string;
  /** Colon-separated uppercase hex. */
  fingerprint_sha256: string;
  /** Certificates served, including the leaf. */
  chain_length: number;
  /** True for one Flowalyzer generated, false for one an admin uploaded. */
  self_signed: boolean;
  /** True within 30 days of not_after. */
  expires_soon: boolean;
  expired: boolean;
  /** Why the uploaded certificate isn't being served, if it isn't. */
  problem?: string;
}

export interface TLSCertificateResponse {
  certificate: TLSCertificateInfo;
  /** Problems that don't stop the certificate from being used. */
  warnings: string[];
  limits: { max_certificate_bytes: number; max_private_key_bytes: number };
}

export const tlsCertificateQueryOptions = queryOptions({
  queryKey: ["tls-certificate"] as const,
  queryFn: ({ signal }) => apiFetch<TLSCertificateResponse>("/api/tls-certificate", { signal }),
});

/** Uploads a PEM certificate chain and private key and starts using them. */
export function uploadTLSCertificate(
  certificate: string,
  privateKey: string,
): Promise<TLSCertificateResponse> {
  return apiFetch<TLSCertificateResponse>("/api/tls-certificate", {
    method: "PUT",
    body: { certificate, private_key: privateKey },
  });
}

/** Replaces an uploaded certificate with a self-signed one. */
export function revertToSelfSigned(): Promise<TLSCertificateResponse> {
  return apiFetch<TLSCertificateResponse>("/api/tls-certificate/self-signed", { method: "POST" });
}

/**
 * Returns a warning about the certificate's expiry for admins, or null when
 * there is nothing to do. A self-signed certificate is renewed
 * automatically before it expires, so it gets a warning only if that
 * failed.
 */
export function expiryWarning(info: TLSCertificateInfo): string | null {
  if (info.expired) {
    return "The web interface's TLS certificate has expired.";
  }
  if (info.expires_soon && !info.self_signed) {
    return "The web interface's TLS certificate expires soon.";
  }
  return null;
}

/** Returns the size of text in bytes, as the server counts it. */
export function byteLength(text: string): number {
  return new TextEncoder().encode(text).length;
}
