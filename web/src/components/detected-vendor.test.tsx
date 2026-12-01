import { fireEvent, render, screen } from "@testing-library/react";
import { describe, expect, it, vi } from "vitest";
import type { DetectedVendor as Detected } from "@/lib/snmp";
import { DetectedVendor } from "./detected-vendor";

const routerOS: Detected = {
  vendor: "MikroTik RouterOS",
  guide: "mikrotik",
  sys_object_id: "1.3.6.1.4.1.14988.1",
  sys_descr: "RouterOS RB5009UG+S+",
};

describe("DetectedVendor", () => {
  it("shows nothing before a poll reads the device", () => {
    const { container } = render(
      <DetectedVendor device={{ vendor_hint: "" }} detected={null} canManage onSetType={vi.fn()} />,
    );
    expect(container).toBeEmptyDOMElement();
  });

  it("suggests the detected guide to an admin for a device without a type", () => {
    const onSetType = vi.fn();
    render(
      <DetectedVendor
        device={{ vendor_hint: "" }}
        detected={routerOS}
        canManage
        onSetType={onSetType}
      />,
    );
    const status = screen.getByRole("status");
    expect(status).toHaveTextContent("This looks like MikroTik RouterOS");
    expect(status).toHaveTextContent("RouterOS RB5009UG+S+");
    fireEvent.click(screen.getByRole("button", { name: "Set type to MikroTik RouterOS" }));
    expect(onSetType).toHaveBeenCalledWith("MikroTik");
  });

  it("disables the button while the type is saved", () => {
    render(
      <DetectedVendor
        device={{ vendor_hint: "" }}
        detected={routerOS}
        canManage
        pending
        onSetType={vi.fn()}
      />,
    );
    expect(screen.getByRole("button", { name: "Set type to MikroTik RouterOS" })).toBeDisabled();
  });

  it("tells viewers that an admin can set the type", () => {
    render(
      <DetectedVendor
        device={{ vendor_hint: "" }}
        detected={routerOS}
        canManage={false}
        onSetType={vi.fn()}
      />,
    );
    expect(screen.getByRole("status")).toHaveTextContent("An admin can set its type.");
    expect(screen.queryByRole("button")).not.toBeInTheDocument();
  });

  it("only informs when the device already has a type, even another one", () => {
    const onSetType = vi.fn();
    render(
      <DetectedVendor
        device={{ vendor_hint: "EdgeOS" }}
        detected={routerOS}
        canManage
        onSetType={onSetType}
      />,
    );
    expect(screen.queryByRole("status")).not.toBeInTheDocument();
    expect(screen.queryByRole("button")).not.toBeInTheDocument();
    expect(screen.getByRole("note", { name: "Detected over SNMP" })).toHaveTextContent(
      "Detected over SNMP: MikroTik RouterOS",
    );
    expect(onSetType).not.toHaveBeenCalled();
  });

  it("names a vendor without a guide, and an unrecognized one by its sysObjectID", () => {
    const { rerender } = render(
      <DetectedVendor
        device={{ vendor_hint: "" }}
        detected={{
          vendor: "Juniper Junos",
          guide: "",
          sys_object_id: "1.3.6.1.4.1.2636.1.1.1.2.164",
          sys_descr: "Juniper Networks, Inc. srx300",
        }}
        canManage
        onSetType={vi.fn()}
      />,
    );
    expect(screen.queryByRole("button")).not.toBeInTheDocument();
    expect(screen.getByRole("note")).toHaveTextContent("Detected over SNMP: Juniper Junos");
    expect(screen.getByRole("note")).toHaveTextContent("Juniper Networks, Inc. srx300");

    rerender(
      <DetectedVendor
        device={{ vendor_hint: "" }}
        detected={{ vendor: "", guide: "", sys_object_id: "1.3.6.1.4.1.99999.1", sys_descr: "" }}
        canManage
        onSetType={vi.fn()}
      />,
    );
    expect(screen.getByRole("note")).toHaveTextContent(
      "unrecognized vendor (sysObjectID 1.3.6.1.4.1.99999.1)",
    );
  });
});
