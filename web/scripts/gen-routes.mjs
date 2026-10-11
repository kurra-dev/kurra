// Generates src/app/routeTree.gen.ts (gitignored) without starting Vite, so `npm run typecheck` and
// `npm run lint` work on a fresh clone. The Vite plugin regenerates it on dev and build.
import path from "node:path";
import { fileURLToPath } from "node:url";

import { Generator, getConfig } from "@tanstack/router-generator";

const root = path.resolve(path.dirname(fileURLToPath(import.meta.url)), "..");
const appRoot = path.join(root, "src/app");

const config = getConfig(
  {
    target: "react",
    autoCodeSplitting: true,
    routesDirectory: path.join(appRoot, "routes"),
    generatedRouteTree: path.join(appRoot, "routeTree.gen.ts"),
  },
  root,
);
await new Generator({ config, root }).run();
