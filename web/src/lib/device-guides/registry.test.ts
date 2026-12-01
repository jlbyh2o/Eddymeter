import { existsSync } from "node:fs";
import { resolve } from "node:path";
import { describe, expect, it } from "vitest";
import { serverSetup } from "@/test/exporter-setup";
import type { DeviceGuide } from "./registry";
import {
  deviceGuides,
  fillPlaceholders,
  findGuide,
  groupedGuides,
  guideForDetected,
  guideForDevice,
  isIPAddress,
  suggestedPort,
  suggestsAddresses,
  suggestsDetectedType,
  verificationLabel,
} from "./registry";

// These checks run for every guide in ./guides, so a new guide is checked
// without new tests.
describe("the guide registry", () => {
  it("has unique, well-formed IDs and vendor hints", () => {
    const ids = deviceGuides.map((g) => g.id);
    expect(new Set(ids).size).toBe(ids.length);
    for (const id of ids) {
      expect(id).toMatch(/^[a-z0-9]+(-[a-z0-9]+)*$/);
    }
    const hints = deviceGuides.flatMap((g) => (g.vendorHint ? [g.vendorHint.toLowerCase()] : []));
    expect(new Set(hints).size).toBe(hints.length);
  });

  it.each(deviceGuides.map((g) => [g.id, g] as const))("%s is complete", (_id, guide) => {
    expect(guide.label.trim()).not.toBe("");
    expect(guide.summary.trim()).not.toBe("");
    expect(guide.protocols.length).toBeGreaterThan(0);
    expect(guide.defaultPort).toBeGreaterThan(0);
    expect(guide.defaultPort).toBeLessThan(65536);
    expect(guide.snmp.length).toBeGreaterThan(0);
    // Its docs page exists.
    expect(existsSync(resolve(__dirname, "../../../../docs", `${guide.docs}.md`))).toBe(true);
    if (guide.group === "generic") {
      expect(guide.vendorHint).toBeUndefined();
    } else {
      // Device guides say how well they are tested, and which device they're for.
      expect(guide.verification?.versions.trim()).toBeTruthy();
      expect(guide.vendorHint?.trim()).toBeTruthy();
    }
    if (guide.verification?.status === "hardware") {
      // Only MikroTik RouterOS has been tested on real hardware.
      expect(guide.id).toBe("mikrotik");
    }
    if (guide.kind === "steps") {
      expect(guide.setup.length).toBeGreaterThan(0);
      expect(guide.check.length).toBeGreaterThan(0);
      expect(guide.undo.length).toBeGreaterThan(0);
    } else {
      expect(guide.script).toMatch(/^[a-z0-9]+(-[a-z0-9]+)*$/);
      expect(guide.check.trim()).not.toBe("");
      expect(guide.undo.trim()).not.toBe("");
    }
  });

  it("sorts guides by group and then by label, generic guides last", () => {
    const groups = groupedGuides();
    expect(groups.at(-1)?.value).toBe("generic");
    expect(groups.flatMap((g) => g.guides)).toEqual(deviceGuides);
    for (const g of groups) {
      const labels = g.guides.map((guide) => guide.label);
      expect(labels).toEqual([...labels].sort((a, b) => a.localeCompare(b)));
    }
  });

  it("keeps the generic NetFlow and sFlow guides", () => {
    expect(findGuide("netflow")?.group).toBe("generic");
    expect(findGuide("sflow")?.group).toBe("generic");
  });
});

describe("guideForDevice", () => {
  it("picks the guide for the vendor hint, ignoring case", () => {
    expect(guideForDevice({ vendor_hint: "mikrotik", protocol: "IPFIX" }).id).toBe("mikrotik");
  });

  it("falls back to the generic guide for the device's protocol", () => {
    expect(guideForDevice({ vendor_hint: "", protocol: "sFlow" }).id).toBe("sflow");
    expect(guideForDevice({ vendor_hint: "Juniper", protocol: "NetFlow v9" }).id).toBe("netflow");
    expect(guideForDevice({ vendor_hint: "", protocol: "" }).id).toBe("netflow");
  });
});

describe("suggestedPort", () => {
  const sflow = findGuide("sflow");
  const netflow = findGuide("netflow");
  if (!sflow || !netflow) {
    throw new Error("missing generic guides");
  }

  it("suggests the device's default port when the server listens on it", () => {
    expect(suggestedPort(sflow, serverSetup)).toBe(6343);
    expect(suggestedPort(netflow, serverSetup)).toBe(2055);
  });

  it("falls back to a port meant for the guide's protocol", () => {
    const server = {
      ...serverSetup,
      ports: [9995, 9996],
      sflow_ports: [9996],
      suggested_port: 9995,
    };
    expect(suggestedPort(sflow, server)).toBe(9996);
    expect(suggestedPort(netflow, server)).toBe(9995);
  });

  it("doesn't suggest an sFlow port for NetFlow", () => {
    const server = {
      ...serverSetup,
      ports: [2055, 4739],
      sflow_ports: [2055],
      suggested_port: 4739,
    };
    expect(suggestedPort(netflow, server)).toBe(4739);
  });
});

describe("isIPAddress", () => {
  it("accepts IPv4 and IPv6 addresses", () => {
    for (const a of ["192.0.2.10", "0.0.0.0", "2001:db8::10", "::1", "::ffff:192.0.2.1"]) {
      expect(isIPAddress(a)).toBe(true);
    }
  });

  it("rejects anything else", () => {
    for (const a of [
      "foo",
      "10.0.0.0/24",
      "256.1.1.1",
      "1.2.3",
      "2001:db8::g",
      "fe80::1%eth0",
      "",
    ]) {
      expect(isIPAddress(a)).toBe(false);
    }
  });
});

describe("text helpers", () => {
  it("fills placeholders", () => {
    expect(fillPlaceholders("{address}:{port} and {address}", { address: "a", port: 1 })).toBe(
      "a:1 and a",
    );
    expect(fillPlaceholders("{address}:{port}", { address: "", port: 0 })).toBe(
      "<Eddymeter's address>:<port>",
    );
  });

  it("labels verification statuses", () => {
    expect(verificationLabel({ status: "hardware", versions: "RouterOS 7" })).toBe(
      "Tested on hardware (RouterOS 7)",
    );
    expect(verificationLabel({ status: "vm", versions: "OPNsense 26.7" })).toBe(
      "Tested in a virtual machine (OPNsense 26.7)",
    );
    expect(verificationLabel({ status: "vendor-docs", versions: "EdgeOS 2.0" })).toBe(
      "Based on vendor documentation for EdgeOS 2.0, untested",
    );
  });
});

describe("suggestsAddresses", () => {
  const guide = (directionFrom?: "addresses") =>
    ({ ...deviceGuides[0], directionFrom }) as DeviceGuide;

  it("suggests addresses for a device whose guide recommends them", () => {
    expect(suggestsAddresses(guide("addresses"), { direction_from: "interfaces" })).toBe(true);
  });

  it("doesn't once the device uses addresses, or when the guide doesn't say", () => {
    expect(suggestsAddresses(guide("addresses"), { direction_from: "addresses" })).toBe(false);
    expect(suggestsAddresses(guide(), { direction_from: "interfaces" })).toBe(false);
    expect(suggestsAddresses(undefined, { direction_from: "interfaces" })).toBe(false);
  });
});

describe("guideForDetected and suggestsDetectedType", () => {
  it("finds the device-type guide a detected vendor points to", () => {
    expect(guideForDetected({ guide: "mikrotik" })?.label).toBe("MikroTik RouterOS");
    expect(guideForDetected({ guide: "" })).toBeUndefined();
    expect(guideForDetected(null)).toBeUndefined();
    // Unknown guides, and generic guides that aren't a device type, don't count.
    expect(guideForDetected({ guide: "no-such-guide" })).toBeUndefined();
    expect(guideForDetected({ guide: "netflow" })).toBeUndefined();
  });

  it("suggests a type only for a device that has none", () => {
    const mikrotik = guideForDetected({ guide: "mikrotik" });
    expect(suggestsDetectedType(mikrotik, { vendor_hint: "" })).toBe(true);
    expect(suggestsDetectedType(mikrotik, { vendor_hint: "  " })).toBe(true);
    expect(suggestsDetectedType(mikrotik, { vendor_hint: "MikroTik" })).toBe(false);
    expect(suggestsDetectedType(mikrotik, { vendor_hint: "EdgeOS" })).toBe(false);
    expect(suggestsDetectedType(undefined, { vendor_hint: "" })).toBe(false);
  });
});
