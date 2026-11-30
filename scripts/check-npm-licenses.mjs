// Fails if any production npm dependency of the web UI uses a license that is
// not on the allowlist. Development-only tools are not distributed, so only
// production dependencies are checked.
//
// Usage: node scripts/check-npm-licenses.mjs (run from the repository root)
import { execFileSync } from "node:child_process";

const allowed = new Set([
  "0BSD",
  "Apache-2.0",
  "BlueOak-1.0.0",
  "BSD-2-Clause",
  "BSD-3-Clause",
  "CC0-1.0",
  "ISC",
  "MIT",
  "OFL-1.1", // fonts
  "Unlicense",
]);

// Accepts SPDX expressions such as "(MIT OR Apache-2.0)" or "MIT AND ISC".
function isAllowed(expression) {
  const cleaned = expression.replace(/[()]/g, " ").trim();
  return cleaned
    .split(/\s+OR\s+/i)
    .some((option) => option.split(/\s+AND\s+/i).every((id) => allowed.has(id.trim())));
}

const output = execFileSync("pnpm", ["--dir", "web", "licenses", "list", "--prod", "--json"], {
  encoding: "utf8",
});
const byLicense = JSON.parse(output);

const violations = [];
let count = 0;
for (const [license, packages] of Object.entries(byLicense)) {
  for (const pkg of packages) {
    count++;
    if (!isAllowed(license)) {
      violations.push(`${pkg.name}@${pkg.versions.join(", ")}: ${license}`);
    }
  }
}

if (violations.length > 0) {
  console.error("Production dependencies with disallowed licenses:");
  for (const v of violations) console.error(`  ${v}`);
  console.error("\nSee the license rules in CONTRIBUTING.md.");
  process.exit(1);
}
console.log(`Checked ${count} production npm packages: all licenses allowed.`);
