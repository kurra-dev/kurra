import {
  Children,
  Fragment,
  cloneElement,
  isValidElement,
  type ReactElement,
  type ReactNode,
} from "react";

import { kindOf } from "./combobox.kind";
import type {
  ComboboxGroupProps,
  ComboboxItemProps,
  ComboboxContentProps,
} from "./combobox.types";

export type ItemInfo = {
  value: string;
  label: string;
  keywords?: readonly string[];
  disabled?: boolean;
  group: string | null;
  element: ReactElement<ComboboxItemProps>;
};

/** The ComboboxContent element among `children` (through fragments and plain wrappers of elements). */
export function findContent(
  children: ReactNode,
): ReactElement<ComboboxContentProps> | undefined {
  for (const child of Children.toArray(children)) {
    if (!isValidElement(child)) continue;
    if (kindOf(child.type) === "content") {
      return child as ReactElement<ComboboxContentProps>;
    }
    if (child.type === Fragment || typeof child.type === "string") {
      const inner = findContent(
        (child.props as { children?: ReactNode }).children,
      );
      if (inner) return inner;
    }
  }
  return undefined;
}

/** Items in document order, with their group label. Components wrapping items are not seen (like Select). */
export function collectItems(
  children: ReactNode,
  group: string | null = null,
): ItemInfo[] {
  const out: ItemInfo[] = [];
  for (const child of Children.toArray(children)) {
    if (!isValidElement(child)) continue;
    const kind = kindOf(child.type);
    if (kind === "item") {
      const p = child.props as ComboboxItemProps;
      out.push({
        value: p.value,
        label: p.label,
        keywords: p.keywords,
        disabled: p.disabled,
        group,
        element: child as ReactElement<ComboboxItemProps>,
      });
    } else if (kind === "group") {
      const p = child.props as ComboboxGroupProps;
      out.push(...collectItems(p.children, p.label));
    } else if (child.type === Fragment) {
      out.push(
        ...collectItems(
          (child.props as { children?: ReactNode }).children,
          group,
        ),
      );
    }
  }
  return out;
}

/** Keeps only the items in `keep`; a group with none left is dropped. Other nodes pass through. */
export function pruneChildren(
  children: ReactNode,
  keep: ReadonlySet<string>,
): ReactNode {
  return Children.toArray(children).flatMap((child): ReactNode[] => {
    if (!isValidElement(child)) return [child];
    const kind = kindOf(child.type);
    if (kind === "item") {
      return keep.has((child.props as ComboboxItemProps).value) ? [child] : [];
    }
    if (kind === "group") {
      const inner = pruneChildren(
        (child.props as ComboboxGroupProps).children,
        keep,
      );
      return Children.count(inner) === 0
        ? []
        : [cloneElement(child as ReactElement<ComboboxGroupProps>, {}, inner)];
    }
    if (child.type === Fragment) {
      return [
        <Fragment key={child.key}>
          {pruneChildren(
            (child.props as { children?: ReactNode }).children,
            keep,
          )}
        </Fragment>,
      ];
    }
    return [child];
  });
}

/** The first element of a given kind among `children` (an override of a derived row). */
export function findPart(
  children: ReactNode,
  kind: "empty" | "loading" | "error" | "status",
): ReactElement<{ children?: ReactNode }> | undefined {
  for (const child of Children.toArray(children)) {
    if (isValidElement(child) && kindOf(child.type) === kind) {
      return child as ReactElement<{ children?: ReactNode }>;
    }
  }
  return undefined;
}

/** Derived rows are not items: children without them. */
export function withoutParts(children: ReactNode): ReactNode {
  return Children.toArray(children).filter(
    (c) =>
      !(
        isValidElement(c) &&
        ["empty", "loading", "error", "status"].includes(kindOf(c.type) ?? "")
      ),
  );
}
