import { useQueryClient } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";
import { CircleAlertIcon, InfoIcon } from "lucide-react";
import { useState } from "react";
import { GenericExporterGuidance } from "@/components/add-device";
import { Alert, AlertDescription } from "@/components/ui/alert";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Label } from "@/components/ui/label";
import { Textarea } from "@/components/ui/textarea";
import { fieldError } from "@/lib/api";
import { exporterSetupQueryOptions } from "@/lib/exporter-setup";
import { formatListenAddrs, parseListenAddrs } from "@/lib/settings";
import {
  FieldMessages,
  generalError,
  SectionCard,
  type SectionFormProps,
  useSaveSection,
} from "./settings-section";

/**
 * The UDP ports that receive flows, and how to point exporters at them.
 * A change takes effect at once; if a new port can't be opened, the server
 * keeps the old ports and says why. Ports that already failed, for example
 * at startup, don't block a change, and each save tries them again.
 */
export function CollectionSettings({ data, canEdit, onSaved, submitLabel }: SectionFormProps) {
  const saved = data.settings.collection;
  const { server } = data;
  const [text, setText] = useState(formatListenAddrs(saved.listen_addrs));
  const [sflowText, setSFlowText] = useState(formatListenAddrs(saved.sflow_listen_addrs));
  const [problem, setProblem] = useState<string | null>(null);
  const queryClient = useQueryClient();
  const mutation = useSaveSection("collection", (next) => {
    setText(formatListenAddrs(next.settings.collection.listen_addrs));
    setSFlowText(formatListenAddrs(next.settings.collection.sflow_listen_addrs));
    // The exporter setup instructions name the ports.
    void queryClient.invalidateQueries({ queryKey: exporterSetupQueryOptions.queryKey });
    onSaved?.(next);
  });
  // Tries the ports that could not be opened again, by saving the settings
  // unchanged. Unlike a save, it doesn't count as finishing the form.
  const retry = useSaveSection("collection", () => {
    void queryClient.invalidateQueries({ queryKey: exporterSetupQueryOptions.queryKey });
  });
  const dirty =
    text.trim() !== formatListenAddrs(saved.listen_addrs) ||
    sflowText.trim() !== formatListenAddrs(saved.sflow_listen_addrs);
  const sflowError = fieldError(mutation.error, "sflow_listen_addrs");
  const override = server.flow_addrs_override;

  return (
    <SectionCard
      title="Flow collection"
      description="The UDP ports Flowalyzer receives flows on. Every port accepts NetFlow v5, v9, IPFIX, and sFlow v5. Changes take effect immediately."
      canEdit={canEdit}
      dirty={dirty}
      pending={mutation.isPending}
      saved={mutation.isSuccess}
      error={generalError(mutation.error) ?? generalError(retry.error)}
      submitLabel={submitLabel}
      onSubmit={() => {
        const addrs = parseListenAddrs(text);
        if (addrs.length === 0) {
          setProblem("Add at least one port.");
          return;
        }
        setProblem(null);
        retry.reset();
        mutation.mutate({ listen_addrs: addrs, sflow_listen_addrs: parseListenAddrs(sflowText) });
      }}
    >
      {server.flow_listen_problems.length > 0 && (
        <Alert variant="destructive">
          <CircleAlertIcon />
          <AlertDescription>
            <p>Some ports could not be opened, so flows sent to them are lost:</p>
            <ul className="list-disc pl-4">
              {server.flow_listen_problems.map((problem) => (
                <li key={problem}>{problem}</li>
              ))}
            </ul>
            <p>
              Choose other ports, or stop the program that uses them and try again. Saving these
              settings also tries again.
            </p>
            {canEdit && !dirty && (
              <div>
                <Button
                  type="button"
                  variant="outline"
                  size="sm"
                  disabled={mutation.isPending || retry.isPending}
                  onClick={() => retry.mutate(saved)}
                >
                  Try again
                </Button>
              </div>
            )}
          </AlertDescription>
        </Alert>
      )}
      {override && (
        <Alert>
          <InfoIcon />
          <AlertDescription>
            <span>
              The <code className="font-mono">{server.flow_addrs_env}</code> environment variable
              sets the ports to <span className="font-mono">{override.join(", ")}</span>, overriding
              this setting. Changes here are saved and take effect once the variable is removed.
            </span>
          </AlertDescription>
        </Alert>
      )}
      <div className="grid gap-2">
        <Label htmlFor="collection-listen-addrs">NetFlow and IPFIX ports</Label>
        <Textarea
          id="collection-listen-addrs"
          name="collection-listen-addrs"
          className="min-h-20 max-w-sm font-mono"
          spellCheck={false}
          autoCapitalize="none"
          placeholder={"2055\n4739"}
          value={text}
          onChange={(event) => setText(event.target.value)}
          aria-invalid={problem || fieldError(mutation.error, "listen_addrs") ? true : undefined}
        />
        <FieldMessages
          id="collection-listen-addrs"
          error={problem ?? fieldError(mutation.error, "listen_addrs")}
          hint={
            <>
              One per line, up to {data.limits.max_listen_addrs}. A port number listens on every
              address of this server; use <span className="font-mono">address:port</span> to listen
              on one address only. 2055 is the usual NetFlow port and 4739 the IPFIX port.
            </>
          }
        />
      </div>
      <div className="grid gap-2">
        <Label htmlFor="collection-sflow-listen-addrs">sFlow ports</Label>
        <Textarea
          id="collection-sflow-listen-addrs"
          name="collection-sflow-listen-addrs"
          className="min-h-12 max-w-sm font-mono"
          spellCheck={false}
          autoCapitalize="none"
          placeholder="6343"
          value={sflowText}
          onChange={(event) => setSFlowText(event.target.value)}
          aria-invalid={sflowError ? true : undefined}
        />
        <FieldMessages
          id="collection-sflow-listen-addrs"
          error={sflowError}
          hint={
            <>
              Written the same way. 6343 is the standard sFlow port. Leave it empty to close the
              sFlow port; switches can still send sFlow to the ports above.
            </>
          }
        />
      </div>

      <div className="grid gap-2 text-sm">
        <h3 className="font-medium">Listening now</h3>
        {server.flow_listening.length > 0 ? (
          <div className="flex flex-wrap gap-1">
            {server.flow_listening.map((addr) => (
              <Badge key={addr} variant="secondary" className="font-mono">
                UDP {addr}
              </Badge>
            ))}
          </div>
        ) : (
          <p className="text-muted-foreground">Flow collection is not running.</p>
        )}
      </div>

      <div className="grid gap-2 text-sm">
        <h3 className="font-medium">Exporter configuration</h3>
        <GenericExporterGuidance />
        <p className="text-muted-foreground">
          For MikroTik routers, <strong>Add device</strong> on the{" "}
          <Link to="/devices" className="underline underline-offset-4">
            Devices
          </Link>{" "}
          page writes the RouterOS commands for you. New exporters appear there too, and an admin
          approves each one before its flows are stored.
        </p>
      </div>
    </SectionCard>
  );
}

/**
 * The web interface's addresses. They are set with environment variables
 * only, because changing them from the web interface could lock everyone
 * out.
 */
export function WebInterfaceInfo({ data }: { data: SectionFormProps["data"] }) {
  const { server } = data;
  return (
    <div className="grid gap-1 rounded-xl px-4 py-3 text-sm ring-1 ring-foreground/10">
      <h2 className="font-medium">Web interface</h2>
      <p className="text-muted-foreground">
        HTTPS on <span className="font-mono">{server.https_addr}</span>
        {server.http_addr ? (
          <>
            , with plain HTTP on <span className="font-mono">{server.http_addr}</span> redirecting
            to it.
          </>
        ) : (
          "; the plain HTTP redirect is off."
        )}{" "}
        These are set with the <code className="font-mono">FLOWALYZER_HTTPS_ADDR</code> and{" "}
        <code className="font-mono">FLOWALYZER_HTTP_ADDR</code> environment variables, so a mistake
        here can't lock you out.
      </p>
    </div>
  );
}
