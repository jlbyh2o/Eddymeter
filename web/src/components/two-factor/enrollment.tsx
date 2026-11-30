import { useMutation, useQuery } from "@tanstack/react-query";
import { generate } from "lean-qr";
import { toSvgDataURL } from "lean-qr/extras/svg";
import { useMemo, useState } from "react";
import { Field } from "@/components/field";
import { errorText, FormError } from "@/components/form-error";
import { Button } from "@/components/ui/button";
import { beginEnrollment, confirmEnrollment, groupSecret, isCompleteCode } from "@/lib/two-factor";

/**
 * Two-factor setup: shows a new key as a QR code and as text, then turns
 * two-factor on once the user enters a code from their app. onEnabled gets
 * the recovery codes, which the caller must show.
 */
export function TwoFactorEnrollment({
  onEnabled,
  onCancel,
}: {
  onEnabled: (recoveryCodes: string[]) => void;
  onCancel?: () => void;
}) {
  // Starting setup creates a new key on the server. A query, rather than a
  // mutation, makes sure a remount (such as React's development double
  // render) does not create a second key that the QR code would not show.
  // Its key is outside ["auth", ...], so refreshing the two-factor status
  // never starts setup again.
  const enrollment = useQuery({
    queryKey: ["two-factor-enrollment"],
    queryFn: beginEnrollment,
    staleTime: Number.POSITIVE_INFINITY,
    gcTime: 0,
    retry: false,
    refetchOnWindowFocus: false,
    refetchOnReconnect: false,
  });
  const [code, setCode] = useState("");
  const [password, setPassword] = useState("");
  const [problem, setProblem] = useState<string | null>(null);
  const confirm = useMutation({
    mutationFn: () => confirmEnrollment(password, code.replace(/[\s-]/g, "")),
    onSuccess: onEnabled,
  });
  const qr = useMemo(
    () =>
      enrollment.data
        ? toSvgDataURL(generate(enrollment.data.uri), { on: "black", off: "white", pad: 4 })
        : null,
    [enrollment.data],
  );

  if (enrollment.isPending) {
    return <p className="text-sm text-muted-foreground">Creating a key…</p>;
  }
  if (enrollment.isError) {
    return <FormError message={errorText(enrollment.error)} />;
  }

  return (
    <form
      className="grid gap-4"
      onSubmit={(event) => {
        event.preventDefault();
        const invalid = isCompleteCode(code) ? null : "Enter the 6-digit code from your app.";
        setProblem(invalid);
        if (!invalid) {
          confirm.mutate();
        }
      }}
    >
      <ol className="list-decimal space-y-1 pl-5 text-sm">
        <li>
          Open an authenticator app on your phone, such as Google Authenticator, Microsoft
          Authenticator, 1Password, or Bitwarden.
        </li>
        <li>Scan this QR code, or enter the key by hand.</li>
        <li>Enter the 6-digit code the app shows, and your password.</li>
      </ol>
      {qr && (
        <img
          src={qr}
          alt="QR code for your authenticator app"
          className="size-48 justify-self-center rounded-md border"
          style={{ imageRendering: "pixelated" }}
        />
      )}
      <div className="grid gap-1">
        <p className="text-xs text-muted-foreground">Key</p>
        <code className="rounded-md border bg-muted/50 px-3 py-2 font-mono text-sm break-all select-all">
          {groupSecret(enrollment.data.secret)}
        </code>
      </div>
      <FormError message={problem ?? errorText(confirm.error)} />
      <Field
        id="enroll-code"
        label="Code from the app"
        inputMode="numeric"
        autoComplete="one-time-code"
        required
        value={code}
        onChange={(event) => setCode(event.target.value)}
      />
      <Field
        id="enroll-password"
        label="Your password"
        type="password"
        autoComplete="current-password"
        required
        value={password}
        onChange={(event) => setPassword(event.target.value)}
      />
      <div className="flex gap-2">
        <Button type="submit" disabled={confirm.isPending}>
          {confirm.isPending ? "Checking…" : "Turn on two-factor"}
        </Button>
        {onCancel && (
          <Button type="button" variant="outline" onClick={onCancel}>
            Cancel
          </Button>
        )}
      </div>
    </form>
  );
}
