import { useEffect, useRef, useState } from "react";
import { Check, ChevronDown } from "lucide-react";

import { Input } from "@/components/ui/input";
import { cn } from "@/lib/utils";

// Below this count the plain scrollable list is already faster than
// typing a filter — Terraform's hashicorp/aws (45+ versions, see
// VersionDropdownOpen.dc.html) is the case that doesn't scale without
// one, a handful of npm versions doesn't need it.
const FILTER_THRESHOLD = 8;

export type VersionPickerItem = { key: string; label: string };

// VersionPicker replaces the plain shadcn <Select> this screen used to
// render for every version/tag list, however long — see
// VersionDropdownOpen.dc.html's own key: every package detail page used
// to hardcode one version as plain text (plus a 3-4 chip "tagrow" of
// others on 4 ecosystems), which doesn't scale once a real package has
// 45+ cached versions. A native <select> can't offer in-list filtering,
// so this is a small hand-rolled anchored panel rather than another
// Radix primitive — no popover/command component exists in this
// codebase yet, and adding one for a single call site isn't warranted.
export function VersionPicker({
  id,
  items,
  value,
  onSelect,
  placeholder,
  totalLabel,
  disabled,
}: {
  id: string;
  items: VersionPickerItem[];
  value: string;
  onSelect: (key: string) => void;
  placeholder: string;
  totalLabel: string;
  disabled?: boolean;
}) {
  const [open, setOpen] = useState(false);
  const [query, setQuery] = useState("");
  const rootRef = useRef<HTMLDivElement>(null);

  useEffect(() => {
    if (!open) return;
    function onPointerDown(e: MouseEvent) {
      if (rootRef.current && !rootRef.current.contains(e.target as Node)) {
        setOpen(false);
      }
    }
    function onKeyDown(e: KeyboardEvent) {
      if (e.key === "Escape") setOpen(false);
    }
    document.addEventListener("mousedown", onPointerDown);
    document.addEventListener("keydown", onKeyDown);
    return () => {
      document.removeEventListener("mousedown", onPointerDown);
      document.removeEventListener("keydown", onKeyDown);
    };
  }, [open]);

  useEffect(() => {
    if (!open) setQuery("");
  }, [open]);

  const filtered =
    query.trim() === ""
      ? items
      : items.filter((i) => i.label.toLowerCase().includes(query.trim().toLowerCase()));
  const selectedLabel = items.find((i) => i.key === value)?.label ?? placeholder;

  return (
    <div ref={rootRef} className="relative inline-block">
      <button
        id={id}
        type="button"
        disabled={disabled}
        aria-haspopup="listbox"
        aria-expanded={open}
        onClick={() => setOpen((o) => !o)}
        className="inline-flex items-center gap-1 rounded-[4px] bg-surface-alt px-1.5 py-0.5 font-mono text-[12.5px] font-semibold text-text disabled:cursor-not-allowed disabled:opacity-50"
      >
        {selectedLabel}
        <ChevronDown
          className={cn("h-3 w-3 text-text-muted transition-transform", open && "rotate-180")}
          aria-hidden="true"
        />
      </button>

      {open && (
        <div className="absolute left-0 top-full z-50 mt-1 w-[230px] overflow-hidden rounded-[var(--radius)] border border-border-strong bg-surface shadow-md">
          {items.length > FILTER_THRESHOLD && (
            <div className="border-b border-border p-2">
              <Input
                autoFocus
                value={query}
                onChange={(e) => setQuery(e.target.value)}
                placeholder={`Filter ${items.length} ${totalLabel}…`}
                className="h-7 min-h-0 font-mono text-[11.5px]"
              />
            </div>
          )}
          <div role="listbox" aria-labelledby={id} className="max-h-[250px] overflow-y-auto">
            {filtered.length === 0 ? (
              <div className="px-3 py-2 text-[11.5px] text-text-muted">No matches.</div>
            ) : (
              filtered.map((item) => {
                const active = item.key === value;
                return (
                  <button
                    key={item.key}
                    type="button"
                    role="option"
                    aria-selected={active}
                    onClick={() => {
                      onSelect(item.key);
                      setOpen(false);
                    }}
                    className={cn(
                      "flex w-full items-center justify-between gap-2 px-3 py-1.5 text-left font-mono text-xs hover:bg-surface-alt",
                      active && "bg-accent-soft font-semibold text-accent",
                    )}
                  >
                    <span className="truncate">{item.label}</span>
                    {active && <Check className="h-3 w-3 shrink-0" aria-hidden="true" />}
                  </button>
                );
              })
            )}
          </div>
          {items.length > FILTER_THRESHOLD && (
            <div className="border-t border-border bg-surface-alt px-3 py-1.5 text-[10.5px] text-text-muted">
              {items.length} {totalLabel} total — scroll or filter
            </div>
          )}
        </div>
      )}
    </div>
  );
}
