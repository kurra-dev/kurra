import type {
  KbdBinding,
  KbdKey,
  KbdNamedKey,
  KbdRegistrySource,
} from "@/components/kbd";

// The palette draws its own key hints: fixed ids for the footer and one id per `chain` string.
export const KEY = {
  esc: "palette.esc",
  up: "palette.up",
  down: "palette.down",
  enter: "palette.enter",
} as const;
const CHAIN = "palette.chain:";

export const chainId = (chain: string) => `${CHAIN}${chain}`;

const named = (n: KbdNamedKey): KbdBinding => ({
  form: "key",
  key: { named: n },
});
/* eslint-disable lingui/no-unlocalized-strings -- key identifiers, not text */
const FIXED: Record<string, KbdBinding> = {
  [KEY.esc]: named("Esc"),
  [KEY.up]: named("ArrowUp"),
  [KEY.down]: named("ArrowDown"),
  [KEY.enter]: named("Enter"),
};
/* eslint-enable lingui/no-unlocalized-strings */

const cache = new Map<string, KbdBinding | null>();

function parseChain(chain: string): KbdBinding | null {
  const keys: KbdKey[] = chain
    .trim()
    .split(/\s+/)
    .filter(Boolean)
    .map((char) => ({ char }));
  const [a, b, ...rest] = keys;
  if (!a) return null;
  if (!b) return { form: "key", key: a };
  return { form: "sequence", keys: [a, b, ...rest] };
}

/** Stable, static: a chain string always resolves to the same binding object. */
export const paletteKbdRegistry: KbdRegistrySource = {
  resolve(id) {
    const fixed = FIXED[id];
    if (fixed) return fixed;
    if (!id.startsWith(CHAIN)) return null;
    if (!cache.has(id)) cache.set(id, parseChain(id.slice(CHAIN.length)));
    return cache.get(id) ?? null;
  },
  subscribe: () => () => {},
};
