/* eslint-disable lingui/no-unlocalized-strings -- the strings here are component names for dev errors and key names, not copy */
import { useEffect, useLayoutEffect, type KeyboardEvent } from "react";

import { useAnnounce, useControllableState } from "@/hooks";
import { cn } from "@/lib/utils";

import { useMenu } from "./dropdown-menu-context";
import { markPart } from "./dropdown-menu.parts";
import type { DropdownMenuSearchProps } from "./dropdown-menu.types";
import { focusableItems } from "./dropdown-menu.util";
import { searchClass } from "./dropdown-menu.variants";

/** Hand-rolled filter over the items' `textValue` (13 or more items, MNU-02). */
export function DropdownMenuSearch({
  query: queryProp,
  defaultQuery,
  onQueryChange,
  onKeyDown,
  className,
  ...props
}: DropdownMenuSearchProps) {
  const menu = useMenu("DropdownMenuSearch");
  const announce = useAnnounce();
  const [query, setQuery] = useControllableState<string>({
    value: queryProp,
    defaultValue: defaultQuery,
    fallback: "",
    onChange: onQueryChange,
    name: "DropdownMenuSearch query",
  });
  const publish = menu.setQuery;
  useLayoutEffect(() => {
    publish(query);
    return () => publish("");
  }, [query, publish]);
  const { matchCount, messages } = menu;
  const searching = query.trim() !== "";
  useEffect(() => {
    if (searching) {
      announce(messages.resultCount(matchCount), {
        key: "dropdown-menu:results",
      });
    }
  }, [searching, matchCount, messages, announce]);

  const handleKey = (event: KeyboardEvent<HTMLInputElement>) => {
    onKeyDown?.(event);
    if (event.defaultPrevented) return;
    if (event.key === "ArrowDown") {
      event.preventDefault();
      const menuEl = event.currentTarget.closest('[role="menu"]');
      if (menuEl) focusableItems(menuEl)[0]?.focus();
      return;
    }
    // The menu binds typeahead and Tab on every key inside it: keep the typing here.
    if (
      event.key === "Tab" ||
      (event.key.length === 1 && !event.ctrlKey && !event.metaKey)
    ) {
      event.stopPropagation();
    }
  };
  return (
    <input
      data-slot="dropdown-menu-search"
      autoComplete="off"
      {...props}
      type="search"
      value={query}
      onChange={(event) => setQuery(event.target.value)}
      onKeyDown={handleKey}
      className={cn(searchClass, className)}
    />
  );
}
markPart(DropdownMenuSearch, "search");
