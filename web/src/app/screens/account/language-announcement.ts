import { t } from "@lingui/core/macro";

/**
 * Read when the language has finished changing, so it resolves against the new language rather than the one the
 * screen was drawn in. Call it after the switch, never at module load.
 */
export function languageAnnouncement(name: string): string {
  return t({
    id: "account.language-announcement",
    message: `Language set to ${{ name }}`,
    comment:
      "Announced to screen readers after the language changes, in the new language. The placeholder is the new language's name in itself, such as English or Deutsch.",
  });
}
