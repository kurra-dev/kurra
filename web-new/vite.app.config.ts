import fs from "node:fs";
import path from "node:path";
import { fileURLToPath } from "node:url";

import { defineConfig } from "vite";
import react from "@vitejs/plugin-react";
import { lingui } from "@lingui/vite-plugin";
import tailwindcss from "@tailwindcss/vite";
import { tanstackRouter } from "@tanstack/router-plugin/vite";
import tsconfigPaths from "vite-tsconfig-paths";

import { APP_BASE } from "./src/app/lib/app-base";

// The Lingui macros (`t`, `<Trans>`, ...) compile away in Babel. `stripMessageField: false` keeps the English source
// in production bundles: with no catalog loaded, a message renders its own English instead of an opaque id.
const linguiMacro: [string, { stripMessageField: boolean }] = [
  "@lingui/babel-plugin-lingui-macro",
  { stripMessageField: false },
];

// The application (src/app), served under APP_BASE (/dashboard/). Separate from vite.config.ts, which is the
// gallery and visual harness and must keep building unchanged. Build output: dist-app/ (the Go server embeds it).
const root = path.dirname(fileURLToPath(import.meta.url));
const appRoot = path.join(root, "src/app");

// Dev TLS: the session cookie is always Secure, so sign-in needs HTTPS. Falls back to HTTP.
const devTLSDir = path.resolve(root, "../deploy/dev-tls");
const certFile = path.join(devTLSDir, "cert.pem");
const keyFile = path.join(devTLSDir, "key.pem");
const hasDevTLS = fs.existsSync(certFile) && fs.existsSync(keyFile);
if (!hasDevTLS) {
  console.warn(
    "[vite] deploy/dev-tls/{cert,key}.pem not found: serving the app over plain HTTP. Run `make setup-dev` once.",
  );
}

const target = process.env.VITE_PROXY_TARGET ?? "https://localhost:8080";

export default defineConfig({
  root: appRoot,
  base: `${APP_BASE}/`,
  plugins: [
    tanstackRouter({
      target: "react",
      autoCodeSplitting: true,
      routesDirectory: path.join(appRoot, "routes"),
      generatedRouteTree: path.join(appRoot, "routeTree.gen.ts"),
    }),
    react({ babel: { plugins: [linguiMacro] } }),
    lingui(),
    tailwindcss(),
    tsconfigPaths({ root, projects: [path.join(root, "tsconfig.json")] }),
  ],
  build: {
    outDir: path.join(root, "dist-app"),
    emptyOutDir: true,
  },
  server: {
    host: true,
    port: Number(process.env.KURRA_WEBNEW_APP_PORT ?? 5174),
    strictPort: true,
    https: hasDevTLS
      ? { cert: fs.readFileSync(certFile), key: fs.readFileSync(keyFile) }
      : undefined,
    proxy: {
      "/api": { target, changeOrigin: true, secure: false },
      "/oauth": { target, changeOrigin: true, secure: false },
    },
  },
});
