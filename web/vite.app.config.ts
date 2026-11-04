import fs from "node:fs";
import path from "node:path";
import { fileURLToPath } from "node:url";

import { defineConfig, type Plugin } from "vite";
import react from "@vitejs/plugin-react";
import { lingui } from "@lingui/vite-plugin";
import tailwindcss from "@tailwindcss/vite";
import { tanstackRouter } from "@tanstack/router-plugin/vite";

import { APP_BASE } from "./src/app/lib/app-base.ts";

// The Lingui macros (`t`, `<Trans>`, ...) compile away in the plugin's native transform. `descriptorFields: "message"`
// keeps the English source in production bundles: with no catalog loaded, a message renders its own English instead
// of an opaque id.
const linguiMacro = { macro: { descriptorFields: "message" as const } };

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

// Third-party code changes when a dependency does, not when a screen does. Splitting it from the application keeps the
// visitor's cached copy of React and the router across releases; the entry chunk is then only code that changed.
const VENDOR_CHUNKS = [
  {
    name: "vendor-react",
    test: /\/node_modules\/(react|react-dom|scheduler)\//,
    priority: 30,
  },
  {
    name: "vendor-tanstack",
    test: /\/node_modules\/@tanstack\/(react-router|router-core|history|react-query|query-core|react-store|store)\//,
    priority: 20,
  },
  {
    name: "vendor-ui",
    test: /\/node_modules\/(@radix-ui|@floating-ui|aria-hidden|react-remove-scroll[^/]*|use-callback-ref|use-sidecar|get-nonce|cmdk)\//,
    priority: 10,
  },
];

// A barrel (index.ts) only re-exports. Saying so lets Rolldown leave a screen the entry reaches through a barrel, but
// never uses, in that screen's lazy chunk instead of hoisting it into the entry. Stylesheets stay side effects.
const SIDE_EFFECTS = [
  { test: /\.css$/, sideEffects: true },
  {
    test: /\/src\/(components|app\/screens)\/[^/]+\/index\.tsx?$/,
    sideEffects: false,
  },
];

// The source locale has no catalog to load (its text is in the code) and the pseudo-locale is a QA tool for the dev
// server and the tests. Left alone, both would be compiled into the build, hundreds of kilobytes that no visitor loads.
const EMPTY_CATALOG = "\0kurra-empty-catalog";
function withoutSourceCatalogs(): Plugin {
  return {
    name: "kurra-without-source-catalogs",
    apply: "build",
    enforce: "pre",
    resolveId(source) {
      return /\/locales\/(en|en-XA)\/[^/]+\.po(\?.*)?$/.test(source)
        ? EMPTY_CATALOG
        : null;
    },
    load(id) {
      return id === EMPTY_CATALOG ? "export const messages = {};" : null;
    },
  };
}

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
    withoutSourceCatalogs(),
    react(),
    lingui({ macroTransform: linguiMacro }),
    tailwindcss(),
  ],
  resolve: { tsconfigPaths: true },
  build: {
    outDir: path.join(root, "dist-app"),
    emptyOutDir: true,
    rolldownOptions: {
      treeshake: { moduleSideEffects: SIDE_EFFECTS },
      output: { codeSplitting: { groups: VENDOR_CHUNKS } },
    },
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
