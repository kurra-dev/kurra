import {
  Children,
  isValidElement,
  type ComponentProps,
  type ReactNode,
} from "react";

import type { TreeItemProps, TreeNode } from "./tree-view.types";

export type ItemProps = Omit<ComponentProps<"li">, "children" | "role">;
export type InternalNode = TreeNode & { itemProps?: ItemProps };

export const LAZY_PAGE = 100;
export const VIRTUALIZE_ABOVE = 500;

/** The JSX form: a marker component that `Tree` reads, never renders (CC-08). */
export function TreeItem(props: TreeItemProps): ReactNode {
  void props;
  return null;
}

export function nodesFromChildren(children: ReactNode): InternalNode[] {
  const out: InternalNode[] = [];
  Children.forEach(children, (child) => {
    if (!isValidElement<TreeItemProps>(child) || child.type !== TreeItem)
      return;
    const {
      id,
      label,
      version,
      trailing,
      hasChildren,
      childCount,
      unavailable,
      childrenStatus,
      childrenError,
      children: nested,
      ...itemProps
    } = child.props as TreeItemProps & { id: string };
    const kids = nodesFromChildren(nested);
    out.push({
      id,
      label,
      version,
      trailing,
      hasChildren,
      childCount,
      unavailable,
      childrenStatus,
      childrenError,
      children: kids.length > 0 ? kids : undefined,
      itemProps,
    } as InternalNode);
  });
  return out;
}

/** An unavailable node is never expandable (TRE-19), so it has no disclosure. */
export function isParent(node: TreeNode): boolean {
  if (node.unavailable) return false;
  return (
    node.hasChildren === true ||
    (node.children?.length ?? 0) > 0 ||
    node.childrenStatus === "loading" ||
    node.childrenStatus === "error"
  );
}

export const totalChildren = (node: TreeNode) =>
  node.childCount ?? node.children?.length ?? 0;

/** Children that still have to be requested: none loaded yet, or a partial set. */
export const loadedCount = (node: TreeNode) => node.children?.length ?? 0;
export const isPartial = (node: TreeNode) =>
  node.hasChildren === true &&
  (node.children === undefined || loadedCount(node) < totalChildren(node));

export type ItemRow = {
  kind: "item";
  node: InternalNode;
  id: string;
  level: number;
  parentId: string | null;
  posInSet: number;
  setSize: number;
  parent: boolean;
  expanded: boolean;
  /** Last loaded child of a partial set: entering the window asks for the next page (TRE-17). */
  sentinelOf: { id: string; offset: number } | null;
  /** Child rows (items, then the loading or error row) when expanded; nested rendering reads these. */
  kids: FlatRow[];
};
export type ExtraRow = {
  kind: "skeleton" | "message";
  key: string;
  parent: InternalNode;
  level: number;
};
export type FlatRow = ItemRow | ExtraRow;

type Parent = { id: string; partial: boolean; loaded: number } | null;

export function buildRows(
  nodes: readonly InternalNode[],
  expanded: ReadonlySet<string>,
  rootCount: number,
): ItemRow[] {
  const walk = (
    list: readonly InternalNode[],
    level: number,
    parent: Parent,
    setSize: number,
  ): ItemRow[] =>
    list.map((node, i) => {
      const hasKids = isParent(node);
      const open = hasKids && expanded.has(node.id);
      const kids: FlatRow[] = [];
      if (open) {
        if (node.children?.length) {
          kids.push(
            ...walk(
              node.children as readonly InternalNode[],
              level + 1,
              {
                id: node.id,
                partial:
                  isPartial(node) &&
                  node.childrenStatus !== "loading" &&
                  node.childrenStatus !== "error",
                loaded: loadedCount(node),
              },
              totalChildren(node),
            ),
          );
        }
        if (node.childrenStatus === "loading") {
          kids.push({
            kind: "skeleton",
            key: `${node.id}:skeleton`,
            parent: node,
            level: level + 1,
          });
        } else if (node.childrenStatus === "error") {
          kids.push({
            kind: "message",
            key: `${node.id}:message`,
            parent: node,
            level: level + 1,
          });
        }
      }
      return {
        kind: "item",
        node,
        id: node.id,
        level,
        parentId: parent?.id ?? null,
        posInSet: i + 1,
        setSize,
        parent: hasKids,
        expanded: open,
        sentinelOf:
          parent?.partial && i === list.length - 1
            ? { id: parent.id, offset: parent.loaded }
            : null,
        kids,
      };
    });
  return walk(nodes, 1, null, rootCount);
}

/** Depth-first order of what is on screen: the flat list, and the virtualized rows. */
export function linearize(rows: readonly FlatRow[]): FlatRow[] {
  const out: FlatRow[] = [];
  const visit = (list: readonly FlatRow[]) => {
    for (const r of list) {
      out.push(r);
      if (r.kind === "item") visit(r.kids);
    }
  };
  visit(rows);
  return out;
}

export const itemsOf = (rows: readonly FlatRow[]) =>
  rows.filter((r): r is ItemRow => r.kind === "item");

/** Ids of every ancestor of `id`, nearest first. */
export function ancestors(
  items: readonly ItemRow[],
  id: string,
): readonly string[] {
  const byId = new Map(items.map((r) => [r.id, r]));
  const out: string[] = [];
  let cur = byId.get(id)?.parentId ?? null;
  while (cur) {
    out.push(cur);
    cur = byId.get(cur)?.parentId ?? null;
  }
  return out;
}
