/** The source repository on GitHub. */
export const repoUrl = "https://github.com/jlbyh2o/Eddymeter";

/** The user documentation site, built from docs/ in the repository. */
export const docsUrl = "https://jlbyh2o.github.io/Eddymeter/";

/** The URL of a page of the documentation site, given its path under docs/ without ".md". */
export function docsPageUrl(page: string): string {
  return docsUrl + page;
}
