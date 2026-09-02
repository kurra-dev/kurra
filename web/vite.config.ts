import { defineConfig } from "vite";
import react from "@vitejs/plugin-react";
import tailwindcss from "@tailwindcss/vite";
import { tanstackRouter } from "@tanstack/router-plugin/vite";
import tsconfigPaths from "vite-tsconfig-paths";

// Plain client-side SPA — no SSR/Nitro. Built as static output that the
// Go binary go:embeds and serves under /dashboard/*.
// See the frontend plan §2, §5.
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
