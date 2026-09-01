import { defineConfig } from "vite";
import react from "@vitejs/plugin-react";
import tailwindcss from "@tailwindcss/vite";
import { tanstackRouter } from "@tanstack/router-plugin/vite";
import tsconfigPaths from "vite-tsconfig-paths";

// Plain client-side SPA — no SSR/Nitro. Built as static output that the
// Go binary go:embeds and serves under /app/*.
// See the frontend plan §2, §5.
export default defineConfig({
  base: "/app/",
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
    host: true, // bind 0.0.0.0 — needed when this runs inside the `make dev-up` web container
    port: 5173,
    proxy: {
      // Local dev only. Defaults to `make run`'s plain-HTTP :8080; `make
      // dev-up`'s docker-compose sets VITE_PROXY_TARGET to its TLS'd
      // kurra service instead (self-signed cert, hence secure: false).
      "/api": {
        target: process.env.VITE_PROXY_TARGET ?? "http://localhost:8080",
        changeOrigin: true,
        secure: false,
      },
    },
  },
});
