# Documentation site

This directory builds the Markdown in [`../docs`](../docs/README.md) into the
documentation site at <https://jlbyh2o.github.io/Flowalyzer/>, using
[Docusaurus](https://docusaurus.io/). The pages themselves live in `docs/`;
only the site's configuration is here.

- `docusaurus.config.ts`: site settings, offline search, and theme
- `sidebars.ts`: the navigation; add new pages here
- `src/css/custom.css`: small style additions

Run `mise run docs:dev` for a live preview, or `mise run docs:build` to build
the site into `build/`. The build fails on links to missing pages or headings.
The Docs workflow (`.github/workflows/docs.yml`) builds it for pull requests
and publishes it to GitHub Pages from `master`.
