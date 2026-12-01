// Docusaurus configuration for the Flowalyzer documentation site.
//
// The pages themselves are the Markdown files in ../docs, unchanged, so they
// read the same on GitHub and on the site. This directory only holds the site
// generator's configuration. See README.md here for how to build it.
import type * as Preset from "@docusaurus/preset-classic";
import type { Config } from "@docusaurus/types";

const repo = "https://github.com/jlbyh2o/Flowalyzer";

const config: Config = {
  title: "Flowalyzer",
  tagline: "Easy-to-use network flow analysis for business networks",
  url: "https://jlbyh2o.github.io",
  baseUrl: "/Flowalyzer/",
  trailingSlash: false,

  // Broken links between pages fail the build, so they're caught in pull
  // requests before they reach the site.
  onBrokenLinks: "throw",
  onBrokenAnchors: "throw",
  markdown: {
    // Treat .md files as plain CommonMark (with GitHub extensions such as
    // tables), the way GitHub renders them, rather than as MDX.
    format: "detect",
    hooks: {
      onBrokenMarkdownLinks: "throw",
      onBrokenMarkdownImages: "throw",
    },
  },

  i18n: { defaultLocale: "en", locales: ["en"] },

  presets: [
    [
      "classic",
      {
        docs: {
          path: "../docs",
          // Docs are the whole site: docs/README.md is the home page.
          routeBasePath: "/",
          sidebarPath: "./sidebars.ts",
          editUrl: ({ docPath }) => `${repo}/edit/master/docs/${docPath}`,
        },
        blog: false,
        pages: false,
        theme: { customCss: "./src/css/custom.css" },
      } satisfies Preset.Options,
    ],
  ],

  themes: [
    [
      // Offline search: the index is built with the site and searched in the
      // browser, so no external search service is involved.
      "@easyops-cn/docusaurus-search-local",
      {
        indexDocs: true,
        indexBlog: false,
        indexPages: false,
        docsRouteBasePath: "/",
        docsDir: "../docs",
        hashed: true,
        highlightSearchTermsOnTargetPage: true,
      },
    ],
  ],

  themeConfig: {
    colorMode: {
      defaultMode: "light",
      respectPrefersColorScheme: true,
    },
    navbar: {
      title: "Flowalyzer",
      items: [
        { href: `${repo}/releases`, label: "Releases", position: "right" },
        { href: repo, label: "GitHub", position: "right" },
      ],
    },
    footer: {
      style: "dark",
      links: [
        {
          title: "Project",
          items: [
            { label: "GitHub", href: repo },
            { label: "Roadmap", href: `${repo}/blob/master/ROADMAP.md` },
            { label: "Contributing", href: `${repo}/blob/master/CONTRIBUTING.md` },
          ],
        },
        {
          title: "Help",
          items: [
            { label: "Report a problem", href: `${repo}/issues` },
            { label: "Security policy", href: `${repo}/blob/master/SECURITY.md` },
          ],
        },
      ],
      copyright: "Flowalyzer is licensed under the Apache License 2.0.",
    },
    docs: {
      sidebar: { hideable: true },
    },
  } satisfies Preset.ThemeConfig,
};

export default config;
