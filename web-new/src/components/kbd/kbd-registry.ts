/* eslint-disable lingui/no-unlocalized-strings -- ARIA key names for aria-keyshortcuts, read by the browser and never shown */
import type { KbdBinding, KbdModifier, KbdKey, KbdPlatform } from "./kbd-types";

/** Modifiers in display order: Ctrl or Cmd, then Shift (KBD-05). */
export function orderedModifiers(mods: readonly KbdModifier[]): KbdModifier[] {
  return (["mod", "shift"] as const).filter((m) => mods.includes(m));
}

/** ARIA key syntax for one key: `Escape` and `Space`, letters upper-cased (R-35). */
function ariaKey(key: KbdKey): string {
  if ("named" in key) {
    const map = {
      Enter: "Enter",
      Esc: "Escape",
      Tab: "Tab",
      Space: "Space",
    } as const;
    return key.named in map ? map[key.named as keyof typeof map] : key.named;
  }
  return key.char.length === 1 ? key.char.toUpperCase() : key.char;
}

/**
 * `aria-keyshortcuts` value for a binding; undefined for a sequence (ARIA has no syntax for one).
 * With `bothPlatforms` a `mod` chord returns both spellings.
 */
export function ariaShortcutsFor(
  binding: KbdBinding | null,
  platform: KbdPlatform,
  bothPlatforms = false,
): string | undefined {
  if (!binding || binding.form === "sequence") return undefined;
  if (binding.form === "key") return ariaKey(binding.key);
  const key = ariaKey(binding.key);
  const spell = (modName: "Control" | "Meta") =>
    [
      ...orderedModifiers(binding.modifiers).map((m) =>
        m === "mod" ? modName : "Shift",
      ),
      key,
    ].join("+");
  if (bothPlatforms && binding.modifiers.includes("mod"))
    return `${spell("Control")} ${spell("Meta")}`;
  return spell(platform === "apple" ? "Meta" : "Control");
}
