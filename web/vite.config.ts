import fs from "node:fs";
import path from "node:path";
import { fileURLToPath } from "node:url";

import { defineConfig } from "vite";
import react from "@vitejs/plugin-react";
import tailwindcss from "@tailwindcss/vite";
import { tanstackRouter } from "@tanstack/router-plugin/vite";
import tsconfigPaths from "vite-tsconfig-paths";

// Plain client-side SPA — no SSR/Nitro. Built as static output that the
// Go binary go:embeds and serves under /dashboard/*.
// See the frontend plan §2, §5.

// Reuses `make setup-dev`'s cert (deploy/dev-tls/{cert,key}.pem) — the
// same one `make dev-up`'s kurra container serves :8080 with — so
// `frontend-dev` is trusted the same way, no separate cert/warning of
// its own. Not cosmetic: internal/api/session_middleware.go's session
// cookie is always Secure, so a browser simply won't keep it against a
// plain-HTTP origin — sign-in against a real backend doesn't work here
// without this. Falls back to plain HTTP (with a console hint) if the
// cert hasn't been generated yet, rather than failing `frontend-dev`
// outright for anyone not exercising cookie-based login.
const devTLSDir = path.resolve(path.dirname(fileURLToPath(import.meta.url)), "../deploy/dev-tls");
const devTLSCertFile = path.join(devTLSDir, "cert.pem");
const devTLSKeyFile = path.join(devTLSDir, "key.pem");
const hasDevTLS = fs.existsSync(devTLSCertFile) && fs.existsSync(devTLSKeyFile);
if (!hasDevTLS) {
  console.warn(
    "[vite] deploy/dev-tls/{cert,key}.pem not found — serving frontend-dev over plain HTTP.\n" +
      "        Run `make setup-dev` once (generates + trusts a shared self-signed cert,\n" +
      "        the same one `make dev-up` uses) to serve this over HTTPS instead.",
  );
}

export default defineConfig({
  base: "/dashboard/",
  plugins: [
    tanstackRouter({ target: "react", autoCodeSplitting: true }),
    react(),
    tailwindcss(),
    tsconfigPaths(),
  ],
  build: {
    outDir: "dist",
    emptyOutDir: true,
  },
  server: {
    host: true, // bind 0.0.0.0 — lets `make frontend-dev` be reached from outside the container/VM it runs in
    port: 5173,
    https: hasDevTLS
      ? { cert: fs.readFileSync(devTLSCertFile), key: fs.readFileSync(devTLSKeyFile) }
      : undefined,
    proxy: {
      // Local dev only, for `make frontend-dev` (hot-reload iteration
      // against an API served elsewhere — `make dev-up`'s kurra service
      // now serves the web UI itself at :8080/dashboard/, this dev
      // server is a separate opt-in workflow). Defaults to `make run`'s
      // plain-HTTP :8080; point VITE_PROXY_TARGET at
      // https://localhost:8080 instead to proxy to a `make dev-up`
      // stack's TLS'd kurra container (self-signed cert, hence
      // secure: false).
      "/api": {
        target: process.env.VITE_PROXY_TARGET ?? "http://localhost:8080",
        changeOrigin: true,
        secure: false,
      },
      // GitHub OAuth login/callback (internal/api/router.go) — served at
      // the root, same origin as /api in production, so it needs the
      // same dev-only proxy.
      "/oauth": {
        target: process.env.VITE_PROXY_TARGET ?? "http://localhost:8080",
        changeOrigin: true,
        secure: false,
      },
    },
  },
});
