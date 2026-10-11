import { Children, Fragment, isValidElement, type ReactNode } from "react";

import { warnOnce } from "@/hooks";

import { SelectGroup, SelectItem } from "./select.parts";
import { SelectContent } from "./select.content";
import { SelectTrigger } from "./select.trigger";
import type { SelectTriggerProps } from "./select.types";

export type CollectedItem = {
  value: string;
  text: string;
  disabled: boolean;
  caution: boolean;
};
export type CollectedGroup = { label: string | null; items: CollectedItem[] };

/** Depth-first walk of a children tree through fragments; `visit` may claim an element and stop the descent. */
function walk(
  children: ReactNode,
  visit: (el: React.ReactElement<Record<string, unknown>>) => boolean,
) {
  Children.forEach(children, (child) => {
    if (!isValidElement<Record<string, unknown>>(child)) return;
    if (visit(child)) return;
    if (child.type === Fragment) walk(child.props.children as ReactNode, visit);
  });
}

export function findChild<P>(
  children: ReactNode,
  type: unknown,
): { props: P } | null {
  let found: { props: P } | null = null;
  walk(children, (el) => {
    if (el.type !== type) return false;
    found ??= el as unknown as { props: P };
    return true;
  });
  return found;
}

export const findContentChildren = (children: ReactNode): ReactNode =>
  findChild<{ children?: ReactNode }>(children, SelectContent)?.props
    .children ?? null;

export const findTriggerProps = (
  children: ReactNode,
): SelectTriggerProps | null =>
  findChild<SelectTriggerProps>(children, SelectTrigger)?.props ?? null;

/** Items in document order, grouped. Wrapper components inside the content cannot be read (contract 8). */
export function collect(content: ReactNode): CollectedGroup[] {
  const groups: CollectedGroup[] = [];
  const loose: CollectedGroup = { label: null, items: [] };
  const readItem = (props: Record<string, unknown>): CollectedItem => ({
    value: String(props.value),
    text: String(props.children ?? ""),
    disabled: props.disabled === true,
    caution: props.caution === true,
  });
  walk(content, (el) => {
    if (el.type === SelectItem) {
      loose.items.push(readItem(el.props));
      return true;
    }
    if (el.type === SelectGroup) {
      const group: CollectedGroup = {
        label: String(el.props.label ?? ""),
        items: [],
      };
      walk(el.props.children as ReactNode, (inner) => {
        if (inner.type === SelectItem) {
          group.items.push(readItem(inner.props));
          return true;
        }
        return false;
      });
      groups.push(group);
      return true;
    }
    if (el.type !== Fragment) {
      warnOnce(
        "select-wrapper",
        "SelectContent children must be SelectGroup and SelectItem elements directly; a wrapper component cannot be read by the native branch.",
      );
    }
    return false;
  });
  return loose.items.length > 0 ? [loose, ...groups] : groups;
}

export const flatItems = (groups: CollectedGroup[]): CollectedItem[] =>
  groups.flatMap((g) => g.items);
