// npm run test:visual -- <slug> [slug...] [playwright args]
// 1. rebuild the state manifest, 2. capture missing or stale references from the specimen,
// 3. run e2e/components/<slug>.spec.ts. With no slug, runs every component spec.
// --update-reference recaptures the references for the given slugs; other flags go to Playwright.
import { spawnSync } from "node:child_process";
import fs from "node:fs";
import path from "node:path";

const args = process.argv.slice(2);
const slugs = args.filter(
  (a) =>
    !a.startsWith("-") &&
    fs.existsSync(path.join("e2e", "components", `${a}.spec.ts`)),
);
const update = args.includes("--update-reference");
const rest = args.filter(
  (a) => !slugs.includes(a) && a !== "--update-reference",
);
const unknown = rest.filter(
  (a) =>
    !a.startsWith("-") &&
    !a.includes(".spec.ts") &&
    fs.existsSync(path.join("src", "components", a)),
);
if (unknown.length) {
  console.error(
    `test:visual: no e2e/components/${unknown[0]}.spec.ts. Create it (visualSuite("${unknown[0]}")).`,
  );
  process.exit(1);
}

const run = (cmd, argv) => {
  const r = spawnSync(cmd, argv, { stdio: "inherit", env: process.env });
  if (r.status !== 0) process.exit(r.status ?? 1);
};

run("npx", ["tsx", "scripts/build-manifest.ts", ...slugs]);
run("npx", [
  "tsx",
  "scripts/spec-reference.ts",
  ...slugs,
  ...(update ? ["--force"] : []),
]);
const specs = slugs.map((s) => `e2e/components/${s}.spec.ts`);
run("npx", [
  "playwright",
  "test",
  ...(specs.length ? specs : ["e2e/components"]),
  ...rest,
]);
