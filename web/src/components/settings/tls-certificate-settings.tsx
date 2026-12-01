import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { TriangleAlertIcon } from "lucide-react";
import type * as React from "react";
import { useState } from "react";
import { errorText, FormError } from "@/components/form-error";
import { Alert, AlertDescription } from "@/components/ui/alert";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import { Label } from "@/components/ui/label";
import { Textarea } from "@/components/ui/textarea";
import { fieldError } from "@/lib/api";
import { formatDateTime, useTimeZone } from "@/lib/settings";
import {
  byteLength,
  expiryWarning,
  revertToSelfSigned,
  type TLSCertificateInfo,
  type TLSCertificateResponse,
  tlsCertificateQueryOptions,
  uploadTLSCertificate,
} from "@/lib/tls-certificate";
import { FieldMessages, generalError } from "./settings-section";

/**
 * The web interface's TLS certificate: its details, and for admins a form
 * to upload one and a button to go back to a self-signed one.
 */
export function TLSCertificateSettings({ canEdit }: { canEdit: boolean }) {
  const queryClient = useQueryClient();
  const query = useQuery(tlsCertificateQueryOptions);
  const [notice, setNotice] = useState<string | null>(null);
  const applied = (next: TLSCertificateResponse, message: string) => {
    queryClient.setQueryData(tlsCertificateQueryOptions.queryKey, next);
    setNotice(message);
  };
  const data = query.data;

  return (
    <Card id="tls-certificate" className="scroll-mt-4">
      <CardHeader>
        <CardTitle>TLS certificate</CardTitle>
        <CardDescription>
          The certificate the web interface is served with. Upload one from your certificate
          authority so browsers trust Flowalyzer without a warning. Changes apply to new connections
          at once, without a restart.
        </CardDescription>
      </CardHeader>
      <CardContent className="grid gap-4">
        <FormError message={errorText(query.error)} />
        {data && (
          <>
            <CertificateWarnings data={data} />
            {notice && (
              <p role="status" className="text-sm text-muted-foreground">
                {notice}
              </p>
            )}
            <CertificateDetails info={data.certificate} />
            {canEdit && (
              <>
                <UploadForm
                  data={data}
                  onUploaded={(next) =>
                    applied(
                      next,
                      "Certificate applied. New connections use it now; reload the page to see it in your browser.",
                    )
                  }
                />
                {/* With a problem, the uploaded certificate is stored but a
                    self-signed one is served; reverting deletes the upload. */}
                {(!data.certificate.self_signed || data.certificate.problem) && (
                  <RevertButton
                    onReverted={(next) => applied(next, "Reverted to a self-signed certificate.")}
                  />
                )}
              </>
            )}
          </>
        )}
      </CardContent>
    </Card>
  );
}

function CertificateWarnings({ data }: { data: TLSCertificateResponse }) {
  const timeZone = useTimeZone();
  const info = data.certificate;
  const expiry = expiryWarning(info);
  const messages = [...data.warnings];
  if (expiry) {
    messages.unshift(`${expiry} Its expiry date is ${formatDateTime(info.not_after, timeZone)}.`);
  }
  return (
    <>
      {info.problem && <FormError message={info.problem} />}
      {messages.length > 0 && (
        <Alert className="border-amber-500/50 text-amber-800 dark:text-amber-300">
          <TriangleAlertIcon />
          <AlertDescription>
            {messages.map((m) => (
              <p key={m}>{m}</p>
            ))}
          </AlertDescription>
        </Alert>
      )}
    </>
  );
}

/** The certificate's subject, names, issuer, validity, and fingerprint. */
export function CertificateDetails({ info }: { info: TLSCertificateInfo }) {
  const timeZone = useTimeZone();
  const names = [...info.dns_names, ...info.ip_addresses];
  return (
    <dl className="grid grid-cols-[max-content_minmax(0,1fr)] gap-x-4 gap-y-2 text-sm">
      <Detail term="Type">
        <Badge variant={info.self_signed ? "outline" : "secondary"}>
          {info.self_signed ? "Self-signed" : "Uploaded"}
        </Badge>
        {info.chain_length > 1 && (
          <span className="ml-2 text-muted-foreground">
            with {info.chain_length - 1} intermediate{" "}
            {info.chain_length === 2 ? "certificate" : "certificates"}
          </span>
        )}
      </Detail>
      <Detail term="Subject">{info.subject}</Detail>
      <Detail term="Names">{names.length > 0 ? names.join(", ") : "None"}</Detail>
      <Detail term="Issuer">{info.issuer}</Detail>
      <Detail term="Valid from">{formatDateTime(info.not_before, timeZone)}</Detail>
      <Detail term="Expires">
        {formatDateTime(info.not_after, timeZone)}
        {info.expired && (
          <Badge variant="destructive" className="ml-2">
            Expired
          </Badge>
        )}
      </Detail>
      <Detail term="SHA-256 fingerprint">
        <span className="font-mono text-xs break-all">{info.fingerprint_sha256}</span>
      </Detail>
    </dl>
  );
}

function Detail({ term, children }: { term: string; children: React.ReactNode }) {
  return (
    <>
      <dt className="text-muted-foreground">{term}</dt>
      <dd className="break-words">{children}</dd>
    </>
  );
}

const pemPlaceholder = (label: string) => `-----BEGIN ${label}-----\n…\n-----END ${label}-----`;

function UploadForm({
  data,
  onUploaded,
}: {
  data: TLSCertificateResponse;
  onUploaded: (next: TLSCertificateResponse) => void;
}) {
  const [certificate, setCertificate] = useState("");
  const [privateKey, setPrivateKey] = useState("");
  const [problems, setProblems] = useState<Record<string, string>>({});
  const mutation = useMutation({
    mutationFn: () => uploadTLSCertificate(certificate, privateKey),
    onSuccess: (next) => {
      setCertificate("");
      setPrivateKey("");
      onUploaded(next);
    },
  });

  function check(): Record<string, string> {
    const found: Record<string, string> = {};
    const { max_certificate_bytes: maxCert, max_private_key_bytes: maxKey } = data.limits;
    if (certificate.trim() === "") {
      found.certificate = "Paste the certificate, or load it from a file.";
    } else if (byteLength(certificate) > maxCert) {
      found.certificate = `The certificate is too large; the limit is ${maxCert / 1024} KiB.`;
    }
    if (privateKey.trim() === "") {
      found.private_key = "Paste the private key, or load it from a file.";
    } else if (byteLength(privateKey) > maxKey) {
      found.private_key = `The private key is too large; the limit is ${maxKey / 1024} KiB.`;
    }
    return found;
  }

  return (
    <form
      aria-label="Upload a certificate"
      className="grid gap-4 border-t pt-4"
      noValidate
      onSubmit={(event) => {
        event.preventDefault();
        const found = check();
        setProblems(found);
        if (Object.keys(found).length === 0) {
          mutation.mutate();
        }
      }}
    >
      <h3 className="text-sm font-medium">Upload a certificate</h3>
      <FormError message={generalError(mutation.error)} />
      <PEMField
        id="tls-upload-certificate"
        label="Certificate (PEM)"
        value={certificate}
        onChange={setCertificate}
        placeholder={pemPlaceholder("CERTIFICATE")}
        error={problems.certificate ?? fieldError(mutation.error, "certificate")}
        hint="The server certificate, followed by any intermediate certificates."
      />
      <PEMField
        id="tls-upload-private-key"
        label="Private key (PEM)"
        value={privateKey}
        onChange={setPrivateKey}
        placeholder={pemPlaceholder("PRIVATE KEY")}
        error={problems.private_key ?? fieldError(mutation.error, "private_key")}
        hint="An RSA, ECDSA, or Ed25519 key without a passphrase. Flowalyzer stores it encrypted."
      />
      <div>
        <Button type="submit" disabled={mutation.isPending}>
          {mutation.isPending ? "Uploading…" : "Upload and apply"}
        </Button>
      </div>
    </form>
  );
}

function PEMField({
  id,
  label,
  value,
  onChange,
  placeholder,
  error,
  hint,
}: {
  id: string;
  label: string;
  value: string;
  onChange: (value: string) => void;
  placeholder: string;
  error?: string;
  hint: string;
}) {
  return (
    <div className="grid gap-2">
      <div className="flex flex-wrap items-center justify-between gap-2">
        <Label htmlFor={id}>{label}</Label>
        <Label className="cursor-pointer text-xs font-normal text-muted-foreground underline underline-offset-4">
          Load from file
          <input
            type="file"
            className="sr-only"
            accept=".pem,.crt,.cer,.key,text/plain,application/x-pem-file"
            onChange={async (event) => {
              const file = event.target.files?.[0];
              event.target.value = "";
              if (file) {
                onChange(await file.text());
              }
            }}
          />
        </Label>
      </div>
      <Textarea
        id={id}
        name={id}
        rows={6}
        spellCheck={false}
        autoComplete="off"
        className="max-h-64 font-mono text-xs"
        placeholder={placeholder}
        value={value}
        onChange={(event) => onChange(event.target.value)}
        aria-invalid={error ? true : undefined}
        aria-describedby={error ? `${id}-error` : undefined}
      />
      <FieldMessages id={id} error={error} hint={hint} />
    </div>
  );
}

function RevertButton({ onReverted }: { onReverted: (next: TLSCertificateResponse) => void }) {
  const [open, setOpen] = useState(false);
  const mutation = useMutation({
    mutationFn: revertToSelfSigned,
    onSuccess: (next) => {
      setOpen(false);
      onReverted(next);
    },
  });

  return (
    <div className="border-t pt-4">
      <Button type="button" variant="outline" onClick={() => setOpen(true)}>
        Revert to a self-signed certificate
      </Button>
      <Dialog
        open={open}
        onOpenChange={(next) => {
          if (!next) {
            mutation.reset();
          }
          setOpen(next);
        }}
      >
        <DialogContent>
          <DialogHeader>
            <DialogTitle>Revert to a self-signed certificate?</DialogTitle>
            <DialogDescription>
              Flowalyzer stops using the uploaded certificate and deletes it. Browsers will warn
              about the self-signed certificate until you accept it.
            </DialogDescription>
          </DialogHeader>
          <FormError message={errorText(mutation.error)} />
          <DialogFooter>
            <Button type="button" variant="outline" onClick={() => setOpen(false)}>
              Cancel
            </Button>
            <Button type="button" disabled={mutation.isPending} onClick={() => mutation.mutate()}>
              Revert
            </Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>
    </div>
  );
}
