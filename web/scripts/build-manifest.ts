import { buildManifest } from "./lib/load-states";

const only = process.argv.slice(2).filter((a) => !a.startsWith("-"));
const manifest = await buildManifest(only);
const states = Object.values(manifest).reduce((n, s) => n + s.length, 0);
console.log(
  `manifest: ${Object.keys(manifest).length} components, ${states} states -> .visual/manifest.json`,
);
