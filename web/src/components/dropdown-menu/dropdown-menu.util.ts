/* eslint-disable lingui/no-unlocalized-strings -- the strings here are component names for dev errors and key names, not copy */
import {
  Children,
  isValidElement,
  useLayoutEffect,
  type ReactNode,
} from "react";

import { useMenu } from "./dropdown-menu-context";

/** Plain text of a node, for typeahead, search and the truncation tooltip. */
export function nodeText(node: ReactNode): string {
  if (node == null || typeof node === "boolean") return "";
  if (typeof node === "string" || typeof node === "number") return String(node);
  if (Array.isArray(node)) return node.map(nodeText).join("");
  if (isValidElement(node)) {
    return nodeText((node.props as { children?: ReactNode }).children);
  }
  return "";
}

/** Hand-rolled filter (8, wrapper 4): case-insensitive substring of the item's text. */
export function useSearchMatch(text: string): boolean {
  const menu = useMenu("DropdownMenuItem");
  const q = menu.query.trim().toLowerCase();
  const matched = q === "" || text.toLowerCase().includes(q);
  const { registerMatch } = menu;
  useLayoutEffect(
    () => (q !== "" && matched ? registerMatch() : undefined),
    [q, matched, registerMatch],
  );
  return matched;
}

export const ITEM_SELECTOR =
  '[role="menuitem"],[role="menuitemcheckbox"],[role="menuitemradio"]';

/** Items that can take focus: an unavailable item stays in, a natively disabled one is out (CC-27). */
export function focusableItems(root: ParentNode): HTMLElement[] {
  return Array.from(root.querySelectorAll<HTMLElement>(ITEM_SELECTOR)).filter(
    (el) =>
      !el.hasAttribute("data-disabled") || el.hasAttribute("data-unavailable"),
  );
}

export const childrenArray = Children.toArray;
