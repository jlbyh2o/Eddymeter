import { useQuery } from "@tanstack/react-query";
import { BookOpenIcon, MessageSquareWarningIcon } from "lucide-react";
import type * as React from "react";
import { useState } from "react";
import { CommandBlock } from "@/components/command-block";
import { errorText, FormError } from "@/components/form-error";
import { Badge } from "@/components/ui/badge";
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
  type DeviceGuide,
  fillPlaceholders,
  guideDocsUrl,
  isIPAddress,
  problemReportUrl,
  type ScriptGuide,
  type Steps,
  suggestedPort,
  type Verification,
  verificationLabel,
} from "@/lib/device-guides/registry";
import {
  type ExporterSetup,
  exporterSetupQueryOptions,
  type ServerAddress,
  scriptSetupQueryOptions,
} from "@/lib/exporter-setup";
import { useDebounced } from "@/lib/use-debounced";

/** How long to wait after typing an address before asking for commands. */
const TYPING_DELAY_MS = 400;

interface Target {
  address: string;
  port: number;
}

/**
 * Renders a line of guide text: `code`, **bold**, and the {address} and
 * {port} placeholders filled in.
 */
export function GuideText({ text, target }: { text: string; target?: Target }) {
  const filled = target ? fillPlaceholders(text, target) : text;
  const parts: React.ReactNode[] = [];
  const pattern = /`([^`]+)`|\*\*([^*]+)\*\*/g;
  let last = 0;
  for (const m of filled.matchAll(pattern)) {
    const at = m.index ?? 0;
    if (at > last) {
      parts.push(filled.slice(last, at));
    }
    parts.push(
      m[1] !== undefined ? (
        <code key={at} className="rounded bg-muted px-1 py-0.5 font-mono text-[0.9em] break-all">
          {m[1]}
        </code>
      ) : (
        <strong key={at} className="font-medium text-foreground">
          {m[2]}
        </strong>
      ),
    );
    last = at + m[0].length;
  }
  if (last < filled.length) {
    parts.push(filled.slice(last));
  }
  return <>{parts}</>;
}

function StepList({
  steps,
  target,
  ordered = false,
}: {
  steps: Steps;
  target?: Target;
  ordered?: boolean;
}) {
  const List = ordered ? "ol" : "ul";
  return (
    <List
      className={`space-y-1 pl-5 text-sm text-muted-foreground ${ordered ? "list-decimal" : "list-disc"}`}
    >
      {steps.map((step) => (
        <li key={step}>
          <GuideText text={step} target={target} />
        </li>
      ))}
    </List>
  );
}

function GuideSection({
  title,
  description,
  children,
}: {
  title: string;
  description?: string;
  children: React.ReactNode;
}) {
  return (
    <section className="space-y-2" aria-label={title}>
      <div>
        <h3 className="font-medium">{title}</h3>
        {description && <p className="text-sm text-muted-foreground">{description}</p>}
      </div>
      {children}
    </section>
  );
}

const verificationVariant = {
  hardware: "success",
  vm: "info",
  "vendor-docs": "warning",
} as const satisfies Record<Verification["status"], string>;

/** A guide's verification status, linking to the problem report form. */
export function VerificationBadge({ guide }: { guide: DeviceGuide }) {
  if (!guide.verification) {
    return null;
  }
  return (
    <Badge
      variant={verificationVariant[guide.verification.status]}
      className="h-auto max-w-full whitespace-normal text-left"
      render={
        <a
          href={problemReportUrl(guide)}
          target="_blank"
          rel="noreferrer"
          title="Did this guide work for you? Report a problem with it."
        />
      }
    >
      {verificationLabel(guide.verification)}
    </Badge>
  );
}

/** What a guide sets up, how well it is tested, and links to its docs page and the problem form. */
export function GuideSummary({ guide }: { guide: DeviceGuide }) {
  return (
    <div className="space-y-2 text-sm">
      <p className="text-muted-foreground">{guide.summary}</p>
      <div className="flex flex-wrap items-center gap-x-4 gap-y-2">
        <VerificationBadge guide={guide} />
        <a
          href={guideDocsUrl(guide)}
          target="_blank"
          rel="noreferrer"
          className="inline-flex items-center gap-1 text-primary underline-offset-4 hover:underline"
        >
          <BookOpenIcon className="size-3.5" />
          Full guide
        </a>
        <a
          href={problemReportUrl(guide)}
          target="_blank"
          rel="noreferrer"
          className="inline-flex items-center gap-1 text-primary underline-offset-4 hover:underline"
        >
          <MessageSquareWarningIcon className="size-3.5" />
          Report a problem with this guide
        </a>
      </div>
    </div>
  );
}

/**
 * A device guide: its summary, a choice of this server's address and flow
 * port, and the steps or commands to set the device up, check it, and undo
 * it, with the address and port filled in.
 */
export function DeviceGuideView({ guide }: { guide: DeviceGuide }) {
  const server = useQuery(exporterSetupQueryOptions);
  return (
    <div className="min-w-0 space-y-5">
      <GuideSummary guide={guide} />
      {server.error ? (
        <FormError message={errorText(server.error)} />
      ) : !server.data ? (
        <p className="text-sm text-muted-foreground">Loading this server's addresses…</p>
      ) : (
        <GuideForm
          // Start over if the guide or the server's addresses or ports
          // change, so the form never keeps a choice that no longer applies.
          key={JSON.stringify([
            guide.id,
            server.data.addresses,
            server.data.ports,
            server.data.sflow_ports,
          ])}
          guide={guide}
          server={server.data}
        />
      )}
    </div>
  );
}

function addressLabel(a: ServerAddress): string {
  return a.interface ? `${a.address} (${a.interface})` : a.address;
}

function GuideForm({ guide, server }: { guide: DeviceGuide; server: ExporterSetup }) {
  const [picked, setPicked] = useState(server.addresses[0]?.address ?? "");
  const [typing, setTyping] = useState(server.addresses.length === 0);
  const [typed, setTyped] = useState("");
  const [port, setPort] = useState(() => suggestedPort(guide, server));

  const typedAddress = useDebounced(typed.trim(), TYPING_DELAY_MS);
  const address = typing ? typedAddress : picked;
  // While the admin types, keep showing the last commands but not an error
  // for an address they haven't finished.
  const stale = typing && typed.trim() !== typedAddress;

  const addressItems = server.addresses.map((a) => ({ value: a.address, label: addressLabel(a) }));
  const portItems = server.ports.map((p) => ({ value: p, label: String(p) }));
  const fieldId = `guide-${guide.id}`;

  return (
    <div className="space-y-5">
      <div className="grid gap-4 sm:grid-cols-[minmax(0,1fr)_auto]">
        <div className="grid min-w-0 gap-2">
          <Label htmlFor={`${fieldId}-address`}>Eddymeter address</Label>
          {typing ? (
            <Input
              id={`${fieldId}-address`}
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
              <SelectTrigger id={`${fieldId}-address`} className="w-full font-mono">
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
            The address the device reaches this server on.{" "}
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
          <Label htmlFor={`${fieldId}-port`}>UDP port</Label>
          {portItems.length > 1 ? (
            <Select
              items={portItems}
              value={port}
              onValueChange={(value) => value && setPort(value)}
            >
              <SelectTrigger id={`${fieldId}-port`} className="w-full font-mono sm:w-28">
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
            <Input
              id={`${fieldId}-port`}
              value={port || "—"}
              readOnly
              className="w-full font-mono sm:w-28"
            />
          )}
        </div>
      </div>

      {port === 0 && (
        <FormError message="Eddymeter isn't listening for flows on any port. Check the collector settings." />
      )}

      {guide.kind === "script" ? (
        <ScriptCommands guide={guide} address={address} port={port} stale={stale} />
      ) : typing && !stale && address !== "" && !isIPAddress(address) ? (
        <FormError message={`"${address}" is not an IP address.`} />
      ) : (
        <div className="space-y-5">
          <GuideSection title="Set up the device">
            <StepList steps={guide.setup} target={{ address, port }} ordered />
          </GuideSection>
          {guide.notes && <StepList steps={guide.notes} target={{ address, port }} />}
          <GuideSection title="Check the configuration">
            <StepList steps={guide.check} target={{ address, port }} />
          </GuideSection>
          <GuideSection title="Undo">
            <StepList steps={guide.undo} target={{ address, port }} />
          </GuideSection>
        </div>
      )}

      <GuideSection title="SNMP (optional)">
        <StepList steps={guide.snmp} target={{ address, port }} />
      </GuideSection>
    </div>
  );
}

function ScriptCommands({
  guide,
  address,
  port,
  stale,
}: {
  guide: ScriptGuide;
  address: string;
  port: number;
  stale: boolean;
}) {
  const commands = useQuery({
    ...scriptSetupQueryOptions(guide.script, address, port),
    enabled: address !== "" && port > 0,
  });
  return (
    <>
      {!stale && <FormError message={errorText(commands.error)} />}
      {commands.data && !commands.data.listening && !stale && (
        <FormError
          message={`Eddymeter isn't receiving flows on ${commands.data.address} port ${commands.data.port}. Check that the device can reach this address.`}
        />
      )}
      {commands.data && address !== "" && (
        <div className="space-y-5">
          <CommandBlock
            title="Setup commands"
            description={`Paste these into ${guide.terminal}. Pasting them again is safe.`}
            code={commands.data.setup}
          />
          {guide.notes && <StepList steps={guide.notes} />}
          <CommandBlock
            title="Check the configuration"
            description={<GuideText text={guide.check} />}
            code={commands.data.verify}
          />
          <CommandBlock
            title="Undo"
            description={<GuideText text={guide.undo} />}
            code={commands.data.undo}
          />
        </div>
      )}
      {!commands.data && commands.isFetching && (
        <p className="text-sm text-muted-foreground">Preparing commands…</p>
      )}
    </>
  );
}
