import fs from "node:fs";
import path from "node:path";
import { createServer } from "vite";

import type { Manifest } from "../../e2e/support/manifest";
import { MANIFEST_PATH, VISUAL_DIR } from "../../e2e/support/manifest";

const DEFAULT_WIDTHS = [840];

/**
 * Load every `*.states.tsx` through Vite's SSR loader (so `import.meta.glob` and the `@/` alias
 * work outside a browser) and write `.visual/manifest.json`. Only metadata is read: `render()` is never called.
 */
export async function buildManifest(only?: string[]): Promise<Manifest> {
  const vite = await createServer({
    configFile: path.resolve("vite.config.ts"),
    server: { middlewareMode: true, hmr: false, watch: null },
    appType: "custom",
    logLevel: "error",
    optimizeDeps: { noDiscovery: true, include: [] },
  });
  try {
    const registry = (await vite.ssrLoadModule("/src/gallery/registry.ts")) as {
      listSlugs: () => string[];
      loadStates: (slug: string) => Promise<
        {
          id: string;
          label: string;
          themes?: ("light" | "dark")[];
          visual?: false;
          widths?: number[];
          density?: "comfortable" | "compact";
          pointer?: "fine" | "coarse";
          interaction?: "hover" | "focus" | "focus-visible" | "active";
          mask?: string[];
          axeDisable?: string[];
        }[]
      >;
    };
    const manifest: Manifest = {};
    for (const slug of registry.listSlugs()) {
      const states = await registry.loadStates(slug);
      const ids = new Set<string>();
      manifest[slug] = states.map((s) => {
        if (ids.has(s.id))
          throw new Error(`${slug}: duplicate state id "${s.id}"`);
        ids.add(s.id);
        return {
          id: s.id,
          label: s.label,
          visual: s.visual !== false,
          themes: s.themes ?? ["light", "dark"],
          widths: s.widths ?? DEFAULT_WIDTHS,
          density: s.density ?? "comfortable",
          pointer: s.pointer ?? "fine",
          interaction: s.interaction ?? null,
          mask: s.mask ?? [],
          axeDisable: s.axeDisable ?? [],
        };
      });
    }
    fs.mkdirSync(VISUAL_DIR, { recursive: true });
    fs.writeFileSync(MANIFEST_PATH, JSON.stringify(manifest, null, 2));
    if (only?.length) {
      const missing = only.filter((s) => !manifest[s]);
      if (missing.length)
        throw new Error(
          `No states file for: ${missing.join(", ")} (expected src/components/<slug>/<slug>.states.tsx)`,
        );
    }
    return manifest;
  } finally {
    await vite.close();
  }
}
