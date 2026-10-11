import fs from "node:fs";
import path from "node:path";
import { fileURLToPath } from "node:url";

import { defineConfig, type Plugin } from "vite";
import react from "@vitejs/plugin-react";
import { lingui } from "@lingui/vite-plugin";
import tailwindcss from "@tailwindcss/vite";
import tsconfigPaths from "vite-tsconfig-paths";

// The Lingui macros (`t`, `<Trans>`, ...) compile away in Babel. `stripMessageField: false` keeps the English source
// in production bundles: with no catalog loaded, a message renders its own English instead of an opaque id.
const linguiMacro: [string, { stripMessageField: boolean }] = [
  "@lingui/babel-plugin-lingui-macro",
  { stripMessageField: false },
];

// Components are router- and data-agnostic: no router plugin, no API proxy,
// no dev TLS, no base path. This app is the component gallery and visual
// harness (src/gallery); the components themselves live in src/components.
const root = path.dirname(fileURLToPath(import.meta.url));

// Serves .visual/ (reference, actual and diff PNGs) at /__visual__/ for the compare page. Dev only.
function visualArtifacts(): Plugin {
  const dir = path.join(root, ".visual");
  const types: Record<string, string> = {
    ".png": "image/png",
    ".json": "application/json",
  };
  return {
    name: "kurra-visual-artifacts",
    configureServer(server) {
      server.middlewares.use("/__visual__", (req, res, next) => {
        const rel = decodeURIComponent((req.url ?? "").split("?")[0] ?? "");
        const file = path.normalize(path.join(dir, rel));
        if (
          !file.startsWith(dir) ||
          !fs.existsSync(file) ||
          !fs.statSync(file).isFile()
        )
          return next();
        res.setHeader(
          "content-type",
          types[path.extname(file)] ?? "application/octet-stream",
        );
        res.setHeader("cache-control", "no-store");
        fs.createReadStream(file).pipe(res);
      });
    },
  };
}

// Several agents can run dev servers side by side: pick a port per agent.
const port = Number(process.env.KURRA_WEBNEW_PORT ?? 5180);

export default defineConfig({
  plugins: [
    react({ babel: { plugins: [linguiMacro] } }),
    lingui(),
    tailwindcss(),
    tsconfigPaths(),
    visualArtifacts(),
  ],
  build: {
    outDir: "dist",
    emptyOutDir: true,
    rollupOptions: {
      input: {
        index: path.join(root, "index.html"),
        compare: path.join(root, "compare.html"),
      },
    },
  },
  server: {
    host: "127.0.0.1",
    port,
    strictPort: true,
  },
  preview: { host: "127.0.0.1", port, strictPort: true },
});
