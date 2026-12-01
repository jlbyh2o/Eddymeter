/**
 * The shape of a device guide: what the Add a device dialog and a device's
 * Setup card show for one device type. Each guide is one file in ./guides,
 * listed in ./guides/index.ts. See docs/adding-a-device-guide.md.
 */

/** Where a guide appears in the device-type picker. */
export type DeviceGroup = "router" | "switch" | "generic";

/** A flow export protocol Eddymeter decodes. */
export type FlowProtocol = "IPFIX" | "NetFlow v9" | "NetFlow v5" | "sFlow v5";

/**
 * How well a guide is known to work, shown as a badge on the guide.
 *
 * - `hardware`: someone followed it on a real device. `versions` names the
 *   firmware, such as "RouterOS 7.20".
 * - `vm`: followed in a virtual machine; `versions` names the version tested,
 *   such as "OPNsense 26.7".
 * - `vendor-docs`: written from the vendor's documentation for `versions`,
 *   such as "EdgeOS 2.0", and not tested yet.
 */
export interface Verification {
  status: "hardware" | "vm" | "vendor-docs";
  versions: string;
}

/**
 * Lines of instructions. Each line may contain `code`, **bold** text, and
 * the placeholders {address} and {port}, which are replaced with the address
 * and port picked in the guide.
 */
export type Steps = string[];

interface GuideBase {
  /**
   * Names the guide: lowercase letters, digits, and hyphens, such as
   * "mikrotik" or "opnsense". It is never shown.
   */
  id: string;
  /** The device type as people know it, such as "MikroTik RouterOS". */
  label: string;
  group: DeviceGroup;
  /**
   * The vendor hint (see /api/devices/{id}/vendor) of devices this guide is
   * for, such as "MikroTik". A device's Setup card shows the guide whose hint
   * matches the device's, ignoring case. Generic guides have none.
   */
  vendorHint?: string;
  /** The protocols the guide sets up, preferred first. */
  protocols: FlowProtocol[];
  /**
   * The device's own default collector port, such as 2055. The guide
   * suggests it when Eddymeter listens on it.
   */
  defaultPort: number;
  /** Shown under the picker: one sentence on what the guide sets up. */
  summary: string;
  /** Tips shown after the setup steps, such as why a setting matters. */
  notes?: Steps;
  /** How to let Eddymeter read the device over SNMP, read-only. */
  snmp: Steps;
  /** The guide's page under docs/, without ".md", such as "exporters/mikrotik-routeros". */
  docs: string;
  /** Required for device guides; generic guides have none. */
  verification?: Verification;
  /**
   * Set to "addresses" when the device's records don't carry interfaces
   * that tell outbound from inbound, for example because it captures on a
   * single interface and reports it as both input and output, or reports an
   * output interface of 0 or 65535. A device of this type that still derives
   * direction from interface roles gets a suggestion on its page to derive
   * it from addresses instead. Leave it out when interface roles work.
   */
  directionFrom?: "addresses";
}

/**
 * A guide whose setup is a command-line script that Eddymeter writes on the
 * server, in internal/setuphelp, with the address and port filled in.
 */
export interface ScriptGuide extends GuideBase {
  kind: "script";
  /** The ID of the script's setuphelp.Guide (internal/setuphelp/guides.go). */
  script: string;
  /** Where to paste the commands, such as "the router's terminal (WinBox, WebFig, or SSH)". */
  terminal: string;
  /** What the check commands' output should show. */
  check: string;
  /** What the undo commands do, and what they leave alone. */
  undo: string;
  /**
   * Whether the script's guide also writes SNMP commands, which a device's
   * SNMP settings then show, and what they are for.
   */
  snmpScript?: SNMPScriptText;
}

/** Descriptions of a script guide's SNMP commands. */
export interface SNMPScriptText {
  /** What the setup commands do. */
  setup: string;
  /** Why to run the restrict commands, if the script writes any. */
  restrict?: string;
  /** What the undo commands do. */
  undo: string;
}

/** A guide whose setup is done in the device's web interface. */
export interface StepsGuide extends GuideBase {
  kind: "steps";
  setup: Steps;
  /** How to check the settings on the device. */
  check: Steps;
  /** How to stop sending flows to Eddymeter. */
  undo: Steps;
}

export type DeviceGuide = ScriptGuide | StepsGuide;
