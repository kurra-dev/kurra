import fs from "node:fs";
import path from "node:path";

export type ManifestState = {
  id: string;
  label: string;
  /** false: skipped by the visual suite; reachable from browser cases through `openState`. */
  visual: boolean;
  themes: ("light" | "dark")[];
  widths: number[];
  density: "comfortable" | "compact";
  pointer: "fine" | "coarse";
  interaction: "hover" | "focus" | "focus-visible" | "active" | null;
  axeDisable: string[];
};

export type Manifest = Record<string, ManifestState[]>;

export const VISUAL_DIR = path.resolve(process.cwd(), ".visual");
export const MANIFEST_PATH = path.join(VISUAL_DIR, "manifest.json");

/** Read the state manifest written by `scripts/build-manifest.ts` (run by `npm run test:visual`). */
export function readManifest(): Manifest {
  if (!fs.existsSync(MANIFEST_PATH)) {
    throw new Error(
      `${MANIFEST_PATH} is missing. Run \`npm run test:visual -- <slug>\` (it builds the manifest first), or \`npx tsx scripts/build-manifest.ts\`.`,
    );
  }
  return JSON.parse(fs.readFileSync(MANIFEST_PATH, "utf8")) as Manifest;
}
