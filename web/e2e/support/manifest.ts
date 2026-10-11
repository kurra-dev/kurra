import fs from "node:fs";
import path from "node:path";

import type { KnownSpecDefect } from "../../src/gallery/types";

/** A mask that only blanks glyph interiors (the specimen sprite stand-in), the one sanctioned use. */
export const isGlyphMask = (selector: string) => /svg\.lucide$/.test(selector);

export type ManifestState = {
  id: string;
  label: string;
  /** false: no specimen cell, skipped by the reference capture and the visual suite. */
  visual: boolean;
  themes: ("light" | "dark")[];
  widths: number[];
  density: "comfortable" | "compact";
  pointer: "fine" | "coarse";
  interaction: "hover" | "focus" | "focus-visible" | "active" | null;
  mask: string[];
  axeDisable: string[];
  knownSpecDefect: KnownSpecDefect | null;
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

export function referencePaths(
  slug: string,
  id: string,
  theme: string,
  width: number,
) {
  const base = path.join(
    VISUAL_DIR,
    "reference",
    slug,
    `${id}.${theme}.${width}`,
  );
  return { png: `${base}.png`, json: `${base}.json` };
}

export function outPaths(
  slug: string,
  id: string,
  theme: string,
  width: number,
) {
  const base = path.join(VISUAL_DIR, "out", slug, `${id}.${theme}.${width}`);
  return {
    actual: `${base}.actual.png`,
    reference: `${base}.reference.png`,
    diff: `${base}.diff.png`,
    json: `${base}.json`,
  };
}
