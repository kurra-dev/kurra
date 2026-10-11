import type { StateDef, StatesModule } from "./types";

// Every `src/components/<slug>/<slug>.states.tsx` is discovered here; nothing to register by hand.
const loaders = import.meta.glob<StatesModule>("../components/*/*.states.tsx");

function slugOf(path: string): string {
  const m = /\/components\/([^/]+)\/[^/]+\.states\.tsx$/.exec(path);
  return m?.[1] ?? path;
}

const bySlug = new Map(
  Object.entries(loaders).map(([p, load]) => [slugOf(p), load]),
);

export function listSlugs(): string[] {
  return [...bySlug.keys()].sort();
}

export async function loadStates(slug: string): Promise<StateDef[]> {
  const load = bySlug.get(slug);
  if (!load) return [];
  return (await load()).states;
}

export async function loadAllStates(): Promise<Record<string, StateDef[]>> {
  const entries = await Promise.all(
    listSlugs().map(async (s) => [s, await loadStates(s)] as const),
  );
  return Object.fromEntries(entries);
}
