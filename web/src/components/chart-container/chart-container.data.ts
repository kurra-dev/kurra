/* eslint-disable lingui/no-unlocalized-strings -- fixture data for the gallery and the tests, not product copy */
import type { ChartCategory } from "./chart-container.types";

// Fixture data shared by the gallery states and the unit tests.
const DAYS = [
  "Sep 23",
  "Sep 24",
  "Sep 25",
  "Sep 26",
  "Sep 27",
  "Sep 28",
  "Sep 29",
];
export const days: readonly ChartCategory[] = DAYS.map((label) => ({
  id: label,
  label,
  detail: `${label}, 2026 (UTC)`,
}));
export const requests = [142, 156, 149, 171, 188, 163, 179].map(
  (v) => v * 1000,
);
export const cacheHits = [133, 147, 141, 163, 178, 153, 169].map(
  (v) => v * 1000,
);
export const cacheMisses = requests.map((v, i) => v - cacheHits[i]!);

export const ecosystems: readonly ChartCategory[] = [
  { id: "npm", label: "npm" },
  { id: "pypi", label: "PyPI" },
  { id: "oci", label: "Docker" },
];
export const allowed = [912, 640, 488];
export const quarantined = [61, 18, 31];
export const blocked = [27, 9, 1];
