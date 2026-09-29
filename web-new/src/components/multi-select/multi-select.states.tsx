import { useLayoutEffect, useRef, useState, type ReactNode } from "react";

import { Icon } from "@/components/icon";
import { suppressTooltipFocus } from "@/components/tooltip";
import { defineStates } from "@/gallery/types";

import { MultiSelect, type MultiSelectOption } from "./index";

// mask: the specimen draws chevron, remove and warning glyphs with its stand-in sprite; production uses lucide.
const MASK = ["svg.lucide"];
const WIDTHS = [360, 840, 1280];

const SCOPES: MultiSelectOption[] = [
  {
    value: "upstreams:read",
    label: "upstreams:read",
    group: "Upstreams",
    mono: true,
  },
  {
    value: "upstreams:write",
    label: "upstreams:write",
    group: "Upstreams",
    mono: true,
  },
  {
    value: "governance:read",
    label: "governance:read",
    group: "Governance",
    mono: true,
  },
  {
    value: "governance:write",
    label: "governance:write",
    group: "Governance",
    mono: true,
  },
  {
    value: "packages:read",
    label: "packages:read",
    group: "Packages",
    mono: true,
  },
  {
    value: "packages:write",
    label: "packages:write",
    group: "Packages",
    mono: true,
  },
  { value: "tokens:read", label: "tokens:read", group: "Tokens", mono: true },
  { value: "tokens:write", label: "tokens:write", group: "Tokens", mono: true },
  {
    value: "tenants:read",
    label: "tenants:read",
    group: "Tenants",
    mono: true,
  },
  {
    value: "tenants:write",
    label: "tenants:write",
    group: "Tenants",
    mono: true,
  },
  {
    value: "members:read",
    label: "members:read",
    group: "Members",
    mono: true,
  },
  {
    value: "members:write",
    label: "members:write",
    group: "Members",
    mono: true,
  },
];
const SEVEN = [
  "upstreams:read",
  "upstreams:write",
  "governance:read",
  "packages:read",
  "tokens:write",
  "tenants:read",
  "members:read",
];

const THIRTY: MultiSelectOption[] = Array.from({ length: 30 }, (_, i) => ({
  value: `scope-${i}:read`,
  label: `scope-${i}:read`,
  group: `Group ${Math.floor(i / 10) + 1}`,
  mono: true,
}));

const VERDICTS: MultiSelectOption[] = [
  { value: "allowed", label: "Allowed" },
  { value: "quarantined", label: "Quarantined" },
  { value: "blocked", label: "Blocked" },
  { value: "scanning", label: "Scanning" },
  { value: "npm", label: "npm" },
  { value: "pypi", label: "PyPI" },
  { value: "maven", label: "Maven" },
  { value: "go", label: "Go" },
];

// The specimen puts the label inside the wrapper as an inline span before the block trigger; the label belongs
// to `field`, so it is scaffolding here.
function Wrap({ children, fill }: { children: ReactNode; fill?: boolean }) {
  return (
    <div
      className={
        fill
          ? "relative w-full"
          : "relative w-full max-w-[400px] @max-cq-sm/vp:max-w-none"
      }
    >
      <span className="text-body-strong text-fg-default">Scopes</span>
      {children}
    </div>
  );
}

// The specimen's error row is `field` text under the box: scaffolding.
function ErrorRow({ children }: { children: string }) {
  return (
    <div className="flex items-center gap-pill-header text-small text-verdict-block">
      <Icon name="warning" size={16} />
      {children}
    </div>
  );
}

// Marks the first chip's remove button as the element the harness focuses.
function FirstRemoveTarget({ children }: { children: ReactNode }) {
  const box = useRef<HTMLDivElement>(null);
  useLayoutEffect(() => {
    // The specimen has no tooltip on the focused remove.
    suppressTooltipFocus(600_000);
    const el = box.current;
    if (!el) return;
    const mark = () =>
      el
        .querySelector('[data-slot="tag-remove"] button')
        ?.setAttribute("data-visual-target", "");
    mark();
    const observer = new MutationObserver(mark);
    observer.observe(el, { childList: true, subtree: true });
    return () => observer.disconnect();
  }, []);
  return (
    <div ref={box} className="contents">
      {children}
    </div>
  );
}

function Demo({
  variant = "form",
  initial = ["upstreams:read"],
  fill,
  options = SCOPES,
  placeholder = "Select scopes",
  defaultOpen,
  remote,
}: {
  variant?: "form" | "filter";
  initial?: string[];
  fill?: boolean;
  options?: MultiSelectOption[];
  placeholder?: string;
  defaultOpen?: boolean;
  remote?: "loading" | "error";
}) {
  const [value, setValue] = useState<readonly string[]>(initial);
  const common = {
    "aria-label": "Scopes",
    variant,
    options,
    value,
    onValueChange: setValue,
    placeholder,
    name: "scopes",
    defaultOpen,
  } as const;
  return (
    <Wrap fill={fill}>
      {remote === "error" ? (
        <MultiSelect
          {...common}
          status="error"
          error={{ message: "Could not load scopes", onRetry: () => {} }}
        />
      ) : (
        <MultiSelect {...common} status={remote} />
      )}
    </Wrap>
  );
}

export const states = defineStates([
  {
    id: "empty",
    label: "empty",
    widths: WIDTHS,
    mask: MASK,
    render: () => (
      <Wrap>
        <MultiSelect
          aria-label="Scopes"
          options={SCOPES}
          placeholder="Select scopes"
        />
      </Wrap>
    ),
  },
  {
    id: "with-chips-and-overflow",
    label: "with chips and overflow",
    widths: WIDTHS,
    mask: MASK,
    knownSpecDefect: {
      pixels: 20675,
      pixelsByCase: {
        light: { 360: 3393, 840: 14876, 1280: 20675 },
        dark: { 360: 3392, 840: 14847, 1280: 20661 },
      },
      allowSizeMismatch: true,
      specSelector: ".x-select-mt-trig",
      reason:
        "The specimen draws 4 chips wide and 2 narrow keyed on vp and wraps the box to 98 to 164 px, with +3 next to 4 chips; MSL-03 and G-83 say 3 chips (2 under 480) decided by the component's own container and a stable height.",
    },
    render: () => (
      <Wrap>
        <MultiSelect
          aria-label="Scopes"
          options={SCOPES}
          defaultValue={SEVEN}
          placeholder="Select scopes"
        />
      </Wrap>
    ),
  },
  {
    id: "chip-focus",
    label: "chip focus",
    widths: WIDTHS,
    mask: MASK,
    interaction: "focus-visible",
    knownSpecDefect: {
      pixels: 410,
      reason:
        "The specimen draws a 20px remove control (its focus ring is 20px); the contract requires a 24px remove target (MSL-04, G-21) and the real Tag draws it, so the ring is 4px larger. The count varies by 192 to 372 px because the icon button's hidden spinner slot rotates under the glyph mask.",
      specSelector: ".x-select-chip button",
    },
    render: () => (
      <Wrap>
        <FirstRemoveTarget>
          <MultiSelect
            aria-label="Scopes"
            options={SCOPES}
            defaultValue={["upstreams:read", "upstreams:write"]}
            placeholder="Select scopes"
          />
        </FirstRemoveTarget>
      </Wrap>
    ),
  },
  {
    id: "error",
    label: "error",
    widths: WIDTHS,
    mask: MASK,
    render: () => (
      <Wrap>
        <MultiSelect
          aria-label="Scopes"
          options={SCOPES}
          placeholder="Select scopes"
          invalid
        />
        <ErrorRow>Choose 1 to 5 scopes.</ErrorRow>
      </Wrap>
    ),
  },
  {
    id: "disabled",
    label: "disabled",
    widths: WIDTHS,
    mask: MASK,
    knownSpecDefect: {
      pixels: 707,
      pixelsByTheme: { dark: 658 },
      reason:
        "The specimen's disabled trigger puts the placeholder text straight in the box (x 9) while its default, focus and error triggers wrap it in a span with 4px inline padding (x 13). The component keeps one placeholder position.",
      specSelector: ".x-select-mt-trig",
    },
    render: () => (
      <Wrap>
        <MultiSelect
          aria-label="Scopes"
          options={SCOPES}
          placeholder="Select scopes"
          disabled
        />
      </Wrap>
    ),
  },
  // The specimen's open column (search, groups, footer) has no .state cell: the live popup is exercised here.
  {
    id: "live-form",
    label: "live form",
    visual: false,
    render: () => <Demo />,
  },
  {
    id: "live-filter",
    label: "live filter",
    visual: false,
    render: () => (
      <Demo variant="filter" initial={[]} placeholder="All verdicts" />
    ),
  },
  {
    id: "live-fill",
    label: "live fill",
    visual: false,
    render: () => <Demo fill initial={SEVEN} />,
  },
  {
    id: "live-verdicts",
    label: "live verdicts",
    visual: false,
    render: () => (
      <Wrap>
        <MultiSelect
          aria-label="Verdict"
          variant="filter"
          options={VERDICTS}
          defaultValue={["blocked"]}
          selectAll
        />
      </Wrap>
    ),
  },
  {
    id: "live-none",
    label: "live none",
    visual: false,
    render: () => <Demo fill initial={[]} />,
  },
  {
    id: "live-three",
    label: "live three",
    visual: false,
    render: () => (
      <Demo
        fill
        initial={["upstreams:read", "upstreams:write", "tokens:read"]}
      />
    ),
  },
  {
    id: "live-short",
    label: "live short",
    visual: false,
    render: () => (
      <Wrap fill>
        <MultiSelect
          aria-label="Verdict"
          options={VERDICTS}
          defaultValue={["allowed", "blocked"]}
          placeholder="All verdicts"
        />
      </Wrap>
    ),
  },
  {
    id: "live-thirty",
    label: "live thirty",
    visual: false,
    render: () => (
      <Demo fill options={THIRTY} initial={THIRTY.map((o) => o.value)} />
    ),
  },
  {
    id: "live-many",
    label: "live many",
    visual: false,
    render: () => <Demo fill initial={SCOPES.map((o) => o.value)} />,
  },
  {
    id: "live-unavailable",
    label: "live unavailable",
    visual: false,
    render: () => (
      <Demo
        options={SCOPES.map((o) =>
          o.value === "tokens:write"
            ? { ...o, unavailable: { reason: "Needs the Admin role" } }
            : o,
        )}
      />
    ),
  },
  {
    id: "live-loading",
    label: "live loading",
    visual: false,
    render: () => <Demo remote="loading" defaultOpen />,
  },
  {
    id: "live-error",
    label: "live error",
    visual: false,
    render: () => <Demo remote="error" defaultOpen />,
  },
]);
