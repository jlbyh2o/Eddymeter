import { useMutation } from "@tanstack/react-query";
import { TriangleAlertIcon } from "lucide-react";
import { useState } from "react";
import { errorText, FormError } from "@/components/form-error";
import { Alert, AlertDescription } from "@/components/ui/alert";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { downloadBackup, MIN_PASSPHRASE_LENGTH, passphraseProblem, saveFile } from "@/lib/backup";

/**
 * Downloads a configuration backup, encrypted with a passphrase the admin
 * chooses. Only admins see it.
 */
export function BackupSettings() {
  const [passphrase, setPassphrase] = useState("");
  const [confirmation, setConfirmation] = useState("");
  const [problem, setProblem] = useState<string | null>(null);
  const mutation = useMutation({
    mutationFn: () => downloadBackup(passphrase),
    onSuccess: (file) => {
      saveFile(file);
      setPassphrase("");
      setConfirmation("");
    },
  });

  return (
    <Card id="backup" className="scroll-mt-4">
      <CardHeader>
        <CardTitle>Backup</CardTitle>
        <CardDescription>
          Download the configuration as one file: settings, users, devices and their interfaces and
          SNMP settings, subnet labels, saved views, and an uploaded TLS certificate. Restore it in
          the setup wizard of a new install, for example to move Flowalyzer to another server. Flow
          data isn't included.
        </CardDescription>
      </CardHeader>
      <CardContent>
        <form
          aria-label="Download a backup"
          className="grid gap-4"
          noValidate
          onSubmit={(event) => {
            event.preventDefault();
            const found = passphraseProblem(passphrase, confirmation);
            setProblem(found);
            if (!found) {
              mutation.mutate();
            }
          }}
        >
          <Alert className="border-amber-500/50 text-amber-800 dark:text-amber-300">
            <TriangleAlertIcon />
            <AlertDescription>
              <p>
                The backup is sensitive. Password hashes, two-factor keys, SNMP credentials, the TLS
                private key, and reference data keys are encrypted with the passphrase, but the rest
                of the configuration, such as device addresses and usernames, is readable. Store the
                file somewhere safe, and keep the passphrase separately: without it, the backup
                can't be restored.
              </p>
            </AlertDescription>
          </Alert>
          <FormError message={problem ?? errorText(mutation.error)} />
          <div className="grid gap-4 sm:grid-cols-2">
            <div className="grid gap-2">
              <Label htmlFor="backup-passphrase">Passphrase</Label>
              <Input
                id="backup-passphrase"
                type="password"
                autoComplete="new-password"
                value={passphrase}
                onChange={(event) => setPassphrase(event.target.value)}
              />
              <p className="text-xs text-muted-foreground">
                At least {MIN_PASSPHRASE_LENGTH} characters.
              </p>
            </div>
            <div className="grid gap-2">
              <Label htmlFor="backup-passphrase-confirm">Confirm passphrase</Label>
              <Input
                id="backup-passphrase-confirm"
                type="password"
                autoComplete="new-password"
                value={confirmation}
                onChange={(event) => setConfirmation(event.target.value)}
              />
            </div>
          </div>
          {mutation.isSuccess && (
            <p role="status" className="text-sm text-muted-foreground">
              Backup downloaded.
            </p>
          )}
          <div>
            <Button type="submit" disabled={mutation.isPending}>
              {mutation.isPending ? "Preparing…" : "Download backup"}
            </Button>
          </div>
        </form>
      </CardContent>
    </Card>
  );
}
