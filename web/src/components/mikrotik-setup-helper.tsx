import { useQuery } from "@tanstack/react-query";
import { useEffect, useState } from "react";
import { CommandBlock } from "@/components/command-block";
import { errorText, FormError } from "@/components/form-error";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "@/components/ui/select";
import {
  type ExporterSetup,
  exporterSetupQueryOptions,
  mikroTikSetupQueryOptions,
  type ServerAddress,
} from "@/lib/exporter-setup";

/** How long to wait after typing an address before asking for commands. */
const TYPING_DELAY_MS = 400;

function useDebounced<T>(value: T, delayMs: number): T {
  const [debounced, setDebounced] = useState(value);
  useEffect(() => {
    const timer = setTimeout(() => setDebounced(value), delayMs);
    return () => clearTimeout(timer);
  }, [value, delayMs]);
  return debounced;
}

function addressLabel(a: ServerAddress): string {
  return a.interface ? `${a.address} (${a.interface})` : a.address;
}

/**
 * Shows RouterOS v7 commands that send Traffic Flow (IPFIX) from a MikroTik
 * router to this server. The admin picks one of the server's addresses, or
 * types another, and one of the ports the collector listens on.
 */
export function MikroTikSetupHelper() {
  const server = useQuery(exporterSetupQueryOptions);

  if (server.error) {
    return <FormError message={errorText(server.error)} />;
  }
  if (!server.data) {
    return <p className="text-sm text-muted-foreground">Loading this server's addresses…</p>;
  }
  // Start over if the server's addresses or ports change, so the form never
  // keeps a choice the server no longer offers.
  const key = JSON.stringify([server.data.addresses, server.data.ports]);
  return <MikroTikSetupForm key={key} server={server.data} />;
}

function MikroTikSetupForm({ server }: { server: ExporterSetup }) {
  const [picked, setPicked] = useState(server.addresses[0]?.address ?? "");
  const [typing, setTyping] = useState(server.addresses.length === 0);
  const [typed, setTyped] = useState("");
  const [port, setPort] = useState(server.suggested_port);

  const typedAddress = useDebounced(typed.trim(), TYPING_DELAY_MS);
  const address = typing ? typedAddress : picked;
  const commands = useQuery({
    ...mikroTikSetupQueryOptions(address, port),
    enabled: address !== "" && port > 0,
  });
  // While the admin types, keep showing the last commands but not an error
  // for an address they haven't finished.
  const stale = typing && typed.trim() !== typedAddress;

  const addressItems = server.addresses.map((a) => ({ value: a.address, label: addressLabel(a) }));
  const portItems = server.ports.map((p) => ({ value: p, label: String(p) }));

  return (
    <div className="space-y-5">
      <div className="grid gap-4 sm:grid-cols-[1fr_auto]">
        <div className="grid gap-2">
          <Label htmlFor="mikrotik-address">Flowalyzer address</Label>
          {typing ? (
            <Input
              id="mikrotik-address"
              value={typed}
              onChange={(e) => setTyped(e.target.value)}
              placeholder="192.0.2.10"
              autoComplete="off"
              spellCheck={false}
            />
          ) : (
            <Select
              items={addressItems}
              value={picked}
              onValueChange={(value) => value && setPicked(value)}
            >
              <SelectTrigger id="mikrotik-address" className="w-full font-mono">
                <SelectValue />
              </SelectTrigger>
              <SelectContent>
                {addressItems.map((item) => (
                  <SelectItem key={item.value} value={item.value} className="font-mono">
                    {item.label}
                  </SelectItem>
                ))}
              </SelectContent>
            </Select>
          )}
          <p className="text-xs text-muted-foreground">
            The address the router reaches this server on.{" "}
            {server.addresses.length > 0 && (
              <Button
                type="button"
                variant="link"
                size="xs"
                className="h-auto p-0 text-xs"
                onClick={() => setTyping(!typing)}
              >
                {typing ? "Pick one of this server's addresses" : "Enter another address"}
              </Button>
            )}
          </p>
        </div>
        <div className="grid content-start gap-2">
          <Label htmlFor="mikrotik-port">UDP port</Label>
          {portItems.length > 1 ? (
            <Select
              items={portItems}
              value={port}
              onValueChange={(value) => value && setPort(value)}
            >
              <SelectTrigger id="mikrotik-port" className="w-28 font-mono">
                <SelectValue />
              </SelectTrigger>
              <SelectContent>
                {portItems.map((item) => (
                  <SelectItem key={item.value} value={item.value} className="font-mono">
                    {item.label}
                  </SelectItem>
                ))}
              </SelectContent>
            </Select>
          ) : (
            <Input id="mikrotik-port" value={port || "—"} readOnly className="w-28 font-mono" />
          )}
        </div>
      </div>

      {port === 0 && (
        <FormError message="Flowalyzer isn't listening for flows on any port. Check the collector settings." />
      )}
      {!stale && <FormError message={errorText(commands.error)} />}
      {commands.data && !commands.data.listening && !stale && (
        <FormError
          message={`Flowalyzer isn't receiving flows on ${commands.data.address} port ${commands.data.port}. Check that the router can reach this address.`}
        />
      )}

      {commands.data && address !== "" && (
        <div className="space-y-5">
          <CommandBlock
            title="Setup commands"
            description="Paste these into the router's terminal (WinBox, WebFig, or SSH). Pasting them again is safe."
            code={commands.data.setup}
          />
          <WhyTheseSettings
            activeTimeout={commands.data.active_flow_timeout}
            inactiveTimeout={commands.data.inactive_flow_timeout}
          />
          <CommandBlock
            title="Check the configuration"
            description="Traffic Flow should show enabled=yes, and the target list this server's address and port."
            code={commands.data.verify}
          />
          <CommandBlock
            title="Undo"
            description="Stops sending flows to this server. Traffic Flow is turned off only if no other targets remain; the timeouts stay as they are."
            code={commands.data.undo}
          />
        </div>
      )}
      {!commands.data && commands.isFetching && (
        <p className="text-sm text-muted-foreground">Preparing commands…</p>
      )}
    </div>
  );
}

function WhyTheseSettings({
  activeTimeout,
  inactiveTimeout,
}: {
  activeTimeout: string;
  inactiveTimeout: string;
}) {
  return (
    <ul className="list-disc space-y-1 pl-5 text-sm text-muted-foreground">
      <li>
        <span className="font-mono">active-flow-timeout={activeTimeout}</span> reports long
        connections every minute. With RouterOS's default of 30 minutes, a large download shows up
        late and all at once.
      </li>
      <li>
        <span className="font-mono">inactive-flow-timeout={inactiveTimeout}</span> reports a
        connection 15 seconds after it goes quiet (the RouterOS default).
      </li>
      <li>
        <span className="font-mono">interfaces=all</span> doesn't double-count: RouterOS reports
        each direction of a connection once, with both its input and output interfaces.
      </li>
      <li>
        The commands first remove any target that already points at this address on one of
        Flowalyzer's ports, so pasting them twice or switching ports doesn't make the router send
        every flow twice. Targets for other collectors are left alone.
      </li>
      <li>
        Within a minute, the router shows up on the Devices page waiting for approval. Its flows are
        stored once an admin approves it.
      </li>
    </ul>
  );
}
