import { useEffect, useRef, type ReactNode } from "react";

import { Skeleton } from "@/components/skeleton";
import { defineStates } from "@/gallery/types";

import { Chip, ChipGroup } from "./index";
import { standInOverflow } from "./chip-scoped-label.standin";

// The specimen's Override host is a ghost button owned by `button`, and its dialog frame is owned
// by `dialog`. Re-drawn with utilities as scaffolding.
const ghostBtn =
  "inline-flex items-center justify-center min-h-control px-pad rounded-control border border-transparent bg-transparent text-fg-muted whitespace-nowrap [font:500_14px/20px_var(--font-sans)] hover:bg-bg-subtle hover:text-fg-default focus-ring";
const row = "flex flex-wrap items-center gap-2";
const scopes = [
  "upstreams:read",
  "upstreams:write",
  "governance:read",
  "tokens:read",
  "tokens:write",
];
const moreScopes = (n: number) => `Show ${n} more scopes`;

// Scaffolding: Chips hidden so only the "+N" trigger draws, as in the specimen's hover/focus cell.
function TriggerOnly({
  id,
  target,
}: {
  id: string;
  target?: "hover" | "focus";
}) {
  const ref = useRef<HTMLDivElement>(null);
  useEffect(() => {
    const button = [...(ref.current?.querySelectorAll("button") ?? [])].find(
      (b) => b.offsetParent !== null,
    );
    if (id === "hover") button?.setAttribute("data-visual-target", "");
    if (target === "focus") button?.focus();
  }, [id, target]);
  return (
    <div ref={ref} className="[&_[data-slot=chip]]:hidden">
      <ChipGroup overflowLabel={moreScopes} className="gap-0">
        {scopes.map((s) => (
          <Chip key={s} mono>
            {s}
          </Chip>
        ))}
      </ChipGroup>
    </div>
  );
}

function Dialog({ children }: { children: ReactNode }) {
  return (
    <div className="grid w-[min(100%,420px)] gap-2 rounded-dialog border border-border-default bg-bg-raised p-4 text-body text-fg-default shadow-dialog">
      <b className="text-sub">Revoke token</b>
      <p className="m-0 text-fg-muted">{children}</p>
    </div>
  );
}

export const states = defineStates([
  {
    id: "chip-text",
    label: "chip, text",
    render: () => <Chip>npm</Chip>,
  },
  {
    id: "chip-mono",
    label: "chip, mono identifier",
    render: () => <Chip mono>upstreams:read</Chip>,
  },
  {
    id: "scoped",
    label: "scoped label",
    render: () => (
      <Chip variant="scoped" label="tenant">
        platform-team
      </Chip>
    ),
  },
  {
    id: "scoped-env",
    label: "scoped label, environment",
    render: () => (
      <Chip variant="scoped" label="env">
        prod
      </Chip>
    ),
  },
  {
    id: "inherited",
    label: "inherited chip and Override",
    mask: ["svg.lucide"], // specimen glyph is a sprite stand-in for lucide
    render: () => (
      <div className={row}>
        <Chip variant="inherited" />
        <button type="button" className={ghostBtn}>
          Override
        </button>
      </div>
    ),
  },
  {
    id: "overflow",
    label: "overflow: 3 visible plus +N button",
    density: "compact",
    render: () => (
      <ChipGroup overflowLabel={moreScopes} renderOverflow={standInOverflow}>
        {scopes.map((s) => (
          <Chip key={s} mono>
            {s}
          </Chip>
        ))}
      </ChipGroup>
    ),
  },
  {
    id: "overflow-hover-focus",
    label: "overflow button hover and focus",
    interaction: "hover",
    density: "compact",
    render: () => (
      <div className={row}>
        <TriggerOnly id="hover" />
        <TriggerOnly id="focus" target="focus" />
      </div>
    ),
  },
  {
    // Chip `loading` shows its skeleton only after the 300 ms delay (CC-42), later than the
    // screenshot; the Skeleton box is drawn directly here and the Chip is proved in loading-chip.
    id: "loading",
    knownSpecDefect: {
      pixels: 336,
      pixelsByTheme: { light: 237, dark: 336 },
      reason:
        "The specimen paints a shimmer gradient over every skeleton bar (.x-data1-sk::after, linear-gradient with --skeleton-shine at opacity .6), against SKL-04 (static fill, no shimmer, G-33) and the skeleton specimen. The real static Skeleton is rendered.",
      specSelector: ".x-data1-sk::after",
    },
    label: "loading",
    render: () => <Skeleton className="h-5 w-16" />,
  },
  {
    id: "loading-chip",
    label: "loading (chip, after delay)",
    visual: false,
    render: () => (
      <div className={row}>
        <Chip loading data-visual-target />
        <Chip mono>upstreams:read</Chip>
      </div>
    ),
  },
  {
    id: "dialog",
    label: "scope chip in a dialog description (G-50)",
    render: () => (
      <Dialog>
        Revoke <span className="[font-family:var(--font-mono)]">ci-deploy</span>{" "}
        in{" "}
        <Chip variant="scoped" label="tenant">
          platform-team
        </Chip>
        . Clients using it will get 401 until a new token is created.
      </Dialog>
    ),
  },
  {
    id: "group-widths",
    label: "group at container widths (behavior)",
    visual: false,
    render: () => (
      <div className="@container/vp w-full">
        <ChipGroup overflowLabel={moreScopes} renderOverflow={standInOverflow}>
          {scopes.map((s) => (
            <Chip key={s} mono>
              {s}
            </Chip>
          ))}
        </ChipGroup>
      </div>
    ),
  },
  {
    id: "group-table",
    label: "group inside a table container (behavior)",
    visual: false,
    render: () => (
      <div className="@container/vp w-full">
        <div className="@container/x-table w-full">
          <ChipGroup
            overflowLabel={moreScopes}
            renderOverflow={standInOverflow}
          >
            {scopes.map((s) => (
              <Chip key={s} mono>
                {s}
              </Chip>
            ))}
          </ChipGroup>
        </div>
      </div>
    ),
  },
]);
