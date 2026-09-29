import type {
  CommandAction,
  CommandDestination,
  CommandPackage,
} from "./command-palette.types";

export const RECENT_CAP = 5;
export const ACTIONS_EMPTY_CAP = 5;
export const GROUP_CAP = 5;
export const SOLO_GROUP_CAP = 8;
/** Packages are asked for from this many characters (CMD-05). */
export const PACKAGE_MIN_CHARS = 2;

type Searchable = {
  label: string;
  context?: string | undefined;
  keywords?: readonly string[] | undefined;
};

const norm = (text: string) => text.trim().toLowerCase();

function matches(item: Searchable, query: string): boolean {
  const hay = [item.label, item.context ?? "", ...(item.keywords ?? [])];
  return hay.some((h) => h.toLowerCase().includes(query));
}

export type CommandGroups = {
  recent: readonly CommandDestination[];
  goTo: readonly CommandDestination[];
  actions: readonly CommandAction[];
  packages: readonly CommandPackage[];
};

/** Pure grouping model (CMD-05): caps, empty-query lists and the package threshold. */
export function groupCommandResults(input: {
  query: string;
  recent: readonly CommandDestination[];
  destinations: readonly CommandDestination[];
  actions: readonly CommandAction[];
  packages: readonly CommandPackage[];
}): CommandGroups {
  const query = norm(input.query);
  const visibleDestinations = input.destinations.filter((d) => !d.hidden);
  const visibleActions = input.actions.filter((a) => !a.hidden);
  if (query === "") {
    return {
      recent: input.recent.filter((d) => !d.hidden).slice(0, RECENT_CAP),
      goTo: visibleDestinations,
      actions: visibleActions.slice(0, ACTIONS_EMPTY_CAP),
      packages: [],
    };
  }
  const goTo = visibleDestinations.filter((d) => matches(d, query));
  const actions = visibleActions.filter((a) => matches(a, query));
  const packages = query.length >= PACKAGE_MIN_CHARS ? [...input.packages] : [];
  const populated = [goTo, actions, packages].filter((g) => g.length > 0);
  const cap = populated.length === 1 ? SOLO_GROUP_CAP : GROUP_CAP;
  return {
    recent: [],
    goTo: goTo.slice(0, cap),
    actions: actions.slice(0, cap),
    packages: packages.slice(0, cap),
  };
}

/** Split `text` around the first case-insensitive match of `query` for the `<mark>`. */
export function splitMatch(
  text: string,
  query: string,
): { before: string; match: string; after: string } | null {
  const q = query.trim();
  if (q === "") return null;
  const at = text.toLowerCase().indexOf(q.toLowerCase());
  if (at < 0) return null;
  return {
    before: text.slice(0, at),
    match: text.slice(at, at + q.length),
    after: text.slice(at + q.length),
  };
}
