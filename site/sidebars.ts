// Navigation for the documentation site. Each entry is a file in ../docs
// without its .md extension; page titles come from each page's first heading.
// To add a page, add its file name to the right section; give it a shorter
// sidebar label with { type: "doc", id, label } if its heading is long.
import type { SidebarsConfig } from "@docusaurus/plugin-content-docs";

const sidebars: SidebarsConfig = {
  docs: [
    { type: "doc", id: "README", label: "Overview" },
    {
      type: "category",
      label: "Getting started",
      collapsible: false,
      items: ["installation", "setup-wizard", "upgrading"],
    },
    {
      type: "category",
      label: "Devices and exporters",
      collapsible: false,
      items: [
        "devices",
        { type: "doc", id: "exporters/mikrotik-routeros", label: "MikroTik RouterOS" },
        { type: "doc", id: "exporters/openwrt", label: "OpenWrt" },
        "exporters/opnsense",
        "exporters/pfsense",
        { type: "doc", id: "exporters/tp-link-omada", label: "TP-Link Omada" },
        { type: "doc", id: "exporters/ubiquiti-edgeos", label: "Ubiquiti EdgeRouter (EdgeOS)" },
        "exporters/sflow",
        "exporters/vyos",
        "interfaces",
        "snmp",
      ],
    },
    {
      type: "category",
      label: "Using Eddymeter",
      collapsible: false,
      items: ["dashboard", "explore", "filter-language", "subnet-labels"],
    },
    {
      type: "category",
      label: "Administration",
      collapsible: true,
      collapsed: false,
      items: ["settings", "two-factor", "audit-log", "backup", "troubleshooting"],
    },
    {
      type: "category",
      label: "Reference",
      collapsible: true,
      collapsed: true,
      items: ["api", "architecture", "adding-a-device-guide"],
    },
  ],
};

export default sidebars;
