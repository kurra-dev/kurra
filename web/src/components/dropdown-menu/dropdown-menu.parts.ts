import { Children, Fragment, isValidElement, type ReactNode } from "react";

export type PartKind =
  | "content"
  | "search"
  | "group"
  | "group-label"
  | "item"
  | "checkbox-item"
  | "radio-group"
  | "radio-item"
  | "separator"
  | "sub"
  | "sub-trigger"
  | "sub-content"
  | "shortcut"
  | "row-trigger";

const parts = new WeakMap<object, PartKind>();

/** Tags a part so the menu can read its consumer's tree (item counts, dev warnings) without importing it. */
export function markPart(component: object, kind: PartKind): void {
  parts.set(component, kind);
}

export function partKindOf(type: unknown): PartKind | undefined {
  return typeof type === "function" ? parts.get(type) : undefined;
}

export type MenuNode = {
  kind: PartKind;
  props: Record<string, unknown>;
  children: MenuNode[];
};

/** The known parts of a children tree, through fragments; unknown wrappers are not entered. */
export function collectMenu(children: ReactNode): MenuNode[] {
  const out: MenuNode[] = [];
  Children.forEach(children, (child) => {
    if (!isValidElement(child)) return;
    const props = child.props as Record<string, unknown> & {
      children?: ReactNode;
    };
    if (child.type === Fragment) {
      out.push(...collectMenu(props.children));
      return;
    }
    const kind =
      typeof child.type === "function" ? parts.get(child.type) : undefined;
    if (!kind) return;
    out.push({ kind, props, children: collectMenu(props.children) });
  });
  return out;
}

const ITEM_KINDS: readonly PartKind[] = [
  "item",
  "checkbox-item",
  "radio-item",
  "sub-trigger",
];

export type MenuAnalysis = {
  items: number;
  groups: number;
  hasSearch: boolean;
  hasRowTrigger: boolean;
  dangerCount: number;
  dangerNotLast: boolean;
  dangerUnseparated: boolean;
  mixedIconGroups: number;
  nestedSub: boolean;
};

function flatItems(nodes: MenuNode[]): MenuNode[] {
  return nodes.flatMap((n) =>
    n.kind === "group" || n.kind === "radio-group"
      ? flatItems(n.children)
      : n.kind === "sub"
        ? n.children.filter((c) => c.kind === "sub-trigger")
        : [n],
  );
}

/** Reads the whole `DropdownMenu` children: the trigger side and the (first) content. */
export function analyzeMenu(children: ReactNode): MenuAnalysis {
  const top = collectMenu(children);
  const content = top.find((n) => n.kind === "content");
  const body = content?.children ?? [];
  const flat = flatItems(body);
  const items = flat.filter((n) => ITEM_KINDS.includes(n.kind));
  const dangerIndexes = flat.reduce<number[]>(
    (acc, n, i) => (n.props.variant === "danger" ? [...acc, i] : acc),
    [],
  );
  const lastItem = flat.reduce(
    (acc, n, i) => (ITEM_KINDS.includes(n.kind) ? i : acc),
    -1,
  );
  const groups = body.filter(
    (n) => n.kind === "group" || n.kind === "radio-group",
  );
  const mixed = groups.filter((g) => {
    const its = g.children.filter((c) => ITEM_KINDS.includes(c.kind));
    const withIcon = its.filter((c) => c.props.icon != null).length;
    return withIcon > 0 && withIcon < its.length;
  });
  const dangerAt = dangerIndexes[0];
  return {
    items: items.length,
    groups: groups.length,
    hasSearch: body.some((n) => n.kind === "search"),
    hasRowTrigger: top.some((n) => n.kind === "row-trigger"),
    dangerCount: dangerIndexes.length,
    dangerNotLast:
      dangerAt !== undefined &&
      (dangerIndexes.length > 1 || dangerAt !== lastItem),
    dangerUnseparated:
      dangerAt !== undefined &&
      dangerAt > 0 &&
      flat[dangerAt - 1]?.kind !== "separator",
    mixedIconGroups: mixed.length,
    nestedSub: body
      .filter((n) => n.kind === "sub")
      .some((s) =>
        s.children
          .filter((c) => c.kind === "sub-content")
          .some((c) => c.children.some((n) => n.kind === "sub")),
      ),
  };
}
