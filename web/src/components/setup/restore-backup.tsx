import { useMutation } from "@tanstack/react-query";
import { ArchiveRestoreIcon, TriangleAlertIcon } from "lucide-react";
import { useState } from "react";
import { errorText, FormError } from "@/components/form-error";
import { Alert, AlertDescription } from "@/components/ui/alert";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import {
  type BackupSummary,
  checkBackup,
  count,
  MAX_BACKUP_BYTES,
  restoreBackup,
} from "@/lib/backup";
import { formatDateTime } from "@/lib/settings";

/**
 * Restores a configuration backup instead of setting up from scratch. It is
 * offered only on a fresh install, before the first admin exists: the
 * admin picks the file, enters its passphrase, checks what it holds, and
 * confirms.
 */
export function RestoreBackup({ onRestored }: { onRestored: () => void }) {
  const [open, setOpen] = useState(false);
  const [file, setFile] = useState<File | null>(null);
  const [passphrase, setPassphrase] = useState("");
  const [problem, setProblem] = useState<string | null>(null);
  // The file is read when it is sent, as text, so its bytes arrive as they
  // are on disk.
  const check = useMutation({
    mutationFn: async ({ file, passphrase }: { file: File; passphrase: string }) =>
      checkBackup(await file.text(), passphrase),
  });
  const restore = useMutation({
    mutationFn: async ({ file, passphrase }: { file: File; passphrase: string }) =>
      restoreBackup(await file.text(), passphrase),
    onSuccess: (restored) => {
      // With warnings, the admin reads them before signing in.
      if (!restored.warnings?.length) {
        onRestored();
      }
    },
  });
  const summary = check.data;
  const warnings = restore.data?.warnings ?? [];

  if (warnings.length > 0) {
    return (
      <Card>
        <CardHeader>
          <CardTitle>Backup restored</CardTitle>
          <CardDescription>
            Setup is finished. Note what couldn't be restored as it was:
          </CardDescription>
        </CardHeader>
        <CardContent className="grid gap-4">
          <Alert className="border-amber-500/50 text-amber-800 dark:text-amber-300">
            <TriangleAlertIcon />
            <AlertDescription>
              {warnings.map((w) => (
                <p key={w}>{w}</p>
              ))}
            </AlertDescription>
          </Alert>
          <div>
            <Button type="button" onClick={onRestored}>
              Sign in
            </Button>
          </div>
        </CardContent>
      </Card>
    );
  }

  // Any change means the backup must be checked again.
  const reset = () => {
    check.reset();
    restore.reset();
    setProblem(null);
  };

  return (
    <Card>
      <CardHeader>
        <CardTitle>Restore from a configuration backup</CardTitle>
        <CardDescription>
          Moving Flowalyzer to a new server? Restore a backup downloaded from Settings instead of
          setting up again. It brings back the settings, users, devices, interfaces, subnet labels,
          and saved views; flow data stays on the old server.
        </CardDescription>
      </CardHeader>
      <CardContent>
        {!open ? (
          <Button type="button" variant="outline" onClick={() => setOpen(true)}>
            <ArchiveRestoreIcon data-icon="inline-start" />
            Restore a backup
          </Button>
        ) : (
          <form
            aria-label="Restore a backup"
            className="grid gap-4"
            noValidate
            onSubmit={(event) => {
              event.preventDefault();
              if (!file) {
                setProblem("Choose the backup file.");
                return;
              }
              if (passphrase === "") {
                setProblem("Enter the passphrase the backup was made with.");
                return;
              }
              setProblem(null);
              if (summary) {
                restore.mutate({ file, passphrase });
              } else {
                check.mutate({ file, passphrase });
              }
            }}
          >
            <FormError message={problem ?? errorText(check.error) ?? errorText(restore.error)} />
            <div className="grid gap-2">
              <Label htmlFor="restore-file">Backup file</Label>
              <Input
                id="restore-file"
                type="file"
                accept=".json,application/json"
                onChange={(event) => {
                  reset();
                  const picked = event.target.files?.[0];
                  if (!picked) {
                    setFile(null);
                    return;
                  }
                  if (picked.size > MAX_BACKUP_BYTES) {
                    setFile(null);
                    setProblem(
                      `The file is too large to be a configuration backup; the limit is ${MAX_BACKUP_BYTES >> 20} MB.`,
                    );
                    return;
                  }
                  setFile(picked);
                }}
              />
            </div>
            <div className="grid gap-2">
              <Label htmlFor="restore-passphrase">Passphrase</Label>
              <Input
                id="restore-passphrase"
                type="password"
                autoComplete="off"
                className="max-w-sm"
                value={passphrase}
                onChange={(event) => {
                  reset();
                  setPassphrase(event.target.value);
                }}
              />
              <p className="text-xs text-muted-foreground">
                The passphrase chosen when the backup was downloaded.
              </p>
            </div>
            {summary && <BackupContents summary={summary} />}
            <div className="flex flex-wrap gap-2">
              <Button type="submit" disabled={check.isPending || restore.isPending}>
                {summary
                  ? restore.isPending
                    ? "Restoring…"
                    : "Restore"
                  : check.isPending
                    ? "Checking…"
                    : "Check backup"}
              </Button>
              <Button
                type="button"
                variant="outline"
                disabled={restore.isPending}
                onClick={() => {
                  reset();
                  setOpen(false);
                  setFile(null);
                  setPassphrase("");
                }}
              >
                Cancel
              </Button>
            </div>
          </form>
        )}
      </CardContent>
    </Card>
  );
}

/** What a checked backup holds, for the admin to confirm. */
export function BackupContents({ summary }: { summary: BackupSummary }) {
  const timeZone = Intl.DateTimeFormat().resolvedOptions().timeZone;
  const devices = `${count(summary.devices, "device", "devices")} with ${count(summary.interfaces, "interface", "interfaces")}`;
  const items = [
    `${count(summary.users, "user", "users")} (${count(summary.admins, "admin", "admins")})`,
    summary.snmp_devices > 0 ? `${devices}, ${summary.snmp_devices} polled with SNMP` : devices,
    count(summary.subnet_labels, "subnet label", "subnet labels"),
    count(summary.saved_views, "saved view", "saved views"),
    summary.tls_certificate ? "An uploaded TLS certificate" : "No uploaded TLS certificate",
  ];
  return (
    <section aria-label="Backup contents" className="grid gap-2 rounded-md border p-4 text-sm">
      <p>
        Made {formatDateTime(summary.created_at, timeZone)} by Flowalyzer{" "}
        {summary.flowalyzer_version || "(unknown version)"}
        {summary.organization_name && <> for {summary.organization_name}</>}. It holds:
      </p>
      <ul className="list-disc space-y-1 pl-5">
        {items.map((item) => (
          <li key={item}>{item}</li>
        ))}
      </ul>
      <p className="text-muted-foreground">
        Restoring replaces the settings and finishes setup. Then sign in with an account from the
        backup.
      </p>
    </section>
  );
}
