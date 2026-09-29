import type { CommandPaletteMessages } from "./command-palette.types";

export const commandPaletteMessages: CommandPaletteMessages = {
  dialogLabel: "Command palette",
  placeholder: "Search packages, go to a page or run an action",
  recentLabel: "Recent",
  goToLabel: "Go to",
  actionsLabel: "Actions",
  packagesLabel: "Packages",
  noResults: (query) => `No results for ${query}`,
  noResultsHint: "Try a package name, or go to Search.",
  searchPackagesFor: (query) => `Search packages for ${query}`,
  searchContext: "Search",
  packageSearchUnavailable:
    "Package search is unavailable. Go to and Actions still work.",
  resultCount: (count) => `${count} ${count === 1 ? "result" : "results"}`,
  escapeLabel: "esc",
  navigateHint: "navigate",
  openHint: "open",
  closeHint: "close",
};
