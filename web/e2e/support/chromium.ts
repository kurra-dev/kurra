// One Chromium configuration for BOTH the reference capture (specimen page) and the harness
// screenshots, so rasterization cannot differ between the two sides of a comparison.

/** Launch args: no font hinting, no LCD text, sRGB. Identical glyph rasterization on every machine. */
export const CHROMIUM_ARGS = [
  "--font-render-hinting=none",
  "--disable-lcd-text",
  "--force-color-profile=srgb",
];

/** Context options shared by both sides. Device scale factor 1, fixed locale and time zone. */
export const CONTEXT_OPTIONS = {
  deviceScaleFactor: 1,
  locale: "en-US",
  timezoneId: "UTC",
  colorScheme: "light" as const,
  // Tokens zero their transition durations under reduce (CC-48), so screenshots never catch a transition.
  reducedMotion: "reduce" as const,
};

/** Screenshot options shared by both sides. */
export const SCREENSHOT_OPTIONS = {
  animations: "disabled" as const,
  caret: "hide" as const,
  scale: "css" as const,
};

/** Coarse-pointer contexts need touch: `hasTouch` makes `(pointer: coarse)` match in Chromium. */
export const COARSE_CONTEXT_OPTIONS = { hasTouch: true };
