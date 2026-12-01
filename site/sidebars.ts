// Navigation for the documentation site. Each entry is a file in ../docs
// without its .md extension; page titles come from each page's first heading.
// To add a page, add its file name to the right section.
import type { SidebarsConfig } from "@docusaurus/plugin-content-docs";

const sidebars: SidebarsConfig = {
  docs: [
    "README",
    {
      type: "category",
      label: "Getting started",
      collapsible: false,
      items: ["installation", "setup-wizard", "upgrading"],
    },
    {
      type: "category",
      label: "Devices",
      collapsible: false,
      items: ["devices", "exporters/mikrotik-routeros", "exporters/sflow", "interfaces", "snmp"],
    },
    {
      type: "category",
      label: "Using Flowalyzer",
      collapsible: false,
      items: ["dashboard", "explore", "filter-language", "subnet-labels"],
    },
    {
      type: "category",
      label: "Administration",
      collapsible: false,
      items: ["settings", "two-factor", "audit-log"],
    },
    {
      type: "category",
      label: "Reference",
      collapsible: false,
      items: ["architecture"],
    },
  ],
};

export default sidebars;
