import { forwardRef, useImperativeHandle, useLayoutEffect, useRef } from "react";

import { segmentQueryForDisplay } from "@/lib/search-query";
import { cn } from "@/lib/utils";
import { Input } from "@/components/ui/input";

// chipClasses gives a recognized qualifier its own background/text color —
// bg-*/15 + text-* is the same soft-pill convention Badge's success/danger
// variants already use, so a chip reads as "not plain text" without
// introducing a new visual language.
//
// px-0.5 -mx-0.5 gives the chip 2px of breathing room on each side without
// actually widening it: padding pushes the *content* 2px in from each
// edge while the equal negative margin pulls the *box* back out by the
// same amount, so the next character in the line still starts exactly
// where it would with no padding at all — only the painted background
// extends those 2px further. That's required here: this overlay sits on
// top of a real (invisible) <input> character-for-character (see
// SearchInput's doc below), and any padding that actually widened the
// chip would push every character after it out of alignment with the
// real ones underneath.
const chipClasses: Record<
  "qualifier" | "excluded-qualifier" | "connective",
  string
> = {
  qualifier: "-mx-0.5 rounded-sm bg-accent/15 px-0.5 text-accent",
  "excluded-qualifier": "-mx-0.5 rounded-sm bg-danger/15 px-0.5 text-danger",
  // Neutral rather than accent/danger: an unquoted "and"/"or" isn't a
  // filter value or an exclusion, it's an operator being silently
  // consumed — text-muted marks that distinctly from both without
  // introducing a third brand color for a two-word vocabulary.
  connective:
    "-mx-0.5 rounded-sm bg-text-muted/15 px-0.5 text-text-muted italic",
};

export interface SearchInputProps {
  id?: string;
  value: string;
  onChange: (value: string) => void;
  /** Fired when the user presses Enter — the point at which a search should actually run. */
  onSearch: (value: string) => void;
  placeholder?: string;
  className?: string;
  /**
   * Extra classes applied to both the overlay and the real input (e.g.
   * padding to make room for a leading icon) — a single prop rather than
   * two, since the pixel-alignment doc above requires both layers to
   * share the same horizontal padding.
   */
  inputClassName?: string;
  onFocus?: () => void;
  onKeyDown?: (e: React.KeyboardEvent<HTMLInputElement>) => void;
  autoFocus?: boolean;
}

/**
 * A single-line search box that highlights recognized "key:value"/
 * "-key:value" qualifiers (see lib/search-query.ts) as colored chips while
 * the user types, and only calls onSearch when they press Enter.
 *
 * There's no real rich-text input here — under the hood this is a plain
 * <input> with its own text made transparent (only its caret shows),
 * layered on top of a non-interactive div that renders the same string
 * with per-token background/text colors. The two must stay pixel-aligned
 * character-for-character for the illusion to hold: same font/padding/
 * border box on both (see the className overrides below), and scrollLeft
 * kept in sync whenever the input scrolls itself to keep the caret in
 * view.
 */
export const SearchInput = forwardRef<HTMLInputElement, SearchInputProps>(function SearchInput(
  {
    id,
    value,
    onChange,
    onSearch,
    placeholder,
    className,
    inputClassName,
    onFocus,
    onKeyDown,
    autoFocus,
  },
  ref,
) {
  const inputRef = useRef<HTMLInputElement>(null);
  const overlayRef = useRef<HTMLDivElement>(null);
  // Exposes the real <input> DOM node to the parent (e.g. global-search.tsx
  // refocusing and placing the caret after applying a qualifier
  // suggestion) — a plain forwarded ref rather than a second prop, since
  // there's nothing SearchInput-specific about it; the parent just wants
  // the underlying input element.
  useImperativeHandle(ref, () => inputRef.current as HTMLInputElement);

  const syncScroll = () => {
    if (inputRef.current && overlayRef.current) {
      overlayRef.current.scrollLeft = inputRef.current.scrollLeft;
    }
  };

  // Typing can scroll the input without a "scroll" event reliably firing
  // in every browser before paint — re-sync after every value change too.
  useLayoutEffect(syncScroll, [value]);

  const segments = segmentQueryForDisplay(value);

  return (
    <div className={cn("relative", className)}>
      <div
        ref={overlayRef}
        aria-hidden="true"
        // flex + items-center: a plain block <div> doesn't vertically
        // center a short line of text inside a much taller content box
        // (min-h-11) the way a real <input> does natively — its text just
        // sits at the top, with all the box's extra height left below it.
        // flex is what makes this line sit centered like the real input's
        // does.
        className={cn(
          "pointer-events-none absolute inset-0 flex items-center overflow-hidden whitespace-pre rounded-[var(--radius)] border border-transparent px-3 py-2 text-sm",
          inputClassName,
        )}
      >
        {value ? (
          // Every segment — including whitespace-only gaps — is wrapped in
          // a real <span>, not a bare string: a *bare* whitespace-only
          // text node between flex items is dropped by flexbox (an
          // "anonymous flex item" of pure white space doesn't render),
          // which would silently eat the space between two adjacent
          // qualifier chips. A <span> is never anonymous, so flexbox
          // keeps it — same fix's other half, alongside items-center
          // above.
          segments.map((segment, i) => (
            <span
              key={i}
              className={
                segment.type === "text" ? undefined : chipClasses[segment.type]
              }
            >
              {segment.text}
            </span>
          ))
        ) : (
          <span className="text-text-muted">{placeholder}</span>
        )}
      </div>
      <Input
        ref={inputRef}
        id={id}
        autoFocus={autoFocus}
        // The real placeholder stays on the actual input (for autofill/
        // screen readers) but is rendered transparent — the overlay above
        // shows the visible copy, since the overlay is what needs to
        // render placeholder text without a chip decoration around it.
        placeholder={placeholder}
        value={value}
        onChange={(e) => onChange(e.target.value)}
        onScroll={syncScroll}
        onFocus={onFocus}
        onKeyDown={(e) => {
          if (e.key === "Enter") {
            e.preventDefault();
            onSearch(value);
          }
          onKeyDown?.(e);
        }}
        className={cn(
          "relative bg-transparent text-transparent caret-text placeholder:text-transparent",
          inputClassName,
        )}
      />
    </div>
  );
});
