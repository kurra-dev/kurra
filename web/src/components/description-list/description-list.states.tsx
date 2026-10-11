import { useEffect, useRef } from "react";

import { Badge } from "@/components/badge";
import { Button } from "@/components/button";
import { Chip } from "@/components/chip-scoped-label";
import { Icon } from "@/components/icon";
import { VerdictPill } from "@/components/verdict-pill";
import { defineStates } from "@/gallery/types";

import {
  DescriptionList,
  DescriptionListGroup,
  DescriptionListItem,
} from "./index";

// The specimen puts the list in a full-width container box; the harness cell shrinks to fit.
const MASK = ["svg.lucide"];
const WIDTHS = [360, 840, 1280];
const DIGEST =
  "sha256:9f2c41d07a3b58e6c1f04a92d7b3e58f60c1a4d92e7b35f8a06c1d94b27e41a";

function Sidebar() {
  return (
    <div className="w-full min-w-0">
      <DescriptionList aria-label="Package facts">
        <DescriptionListGroup label="Cache">
          <DescriptionListItem term="Cached since">
            <time dateTime="2026-09-21T14:02Z" title="2026-09-21 14:02 UTC">
              9 days ago
            </time>
          </DescriptionListItem>
          <DescriptionListItem term="Upstream">
            npmjs <Badge>Mirror</Badge>
          </DescriptionListItem>
          <DescriptionListItem
            term="Digest"
            mono
            truncate="middle"
            copy={{ value: DIGEST, label: "Copy digest" }}
          >
            {DIGEST}
          </DescriptionListItem>
          <DescriptionListItem term="Size">1.4 MB</DescriptionListItem>
        </DescriptionListGroup>
        <DescriptionListGroup label="Policy">
          <DescriptionListItem term="Package license">MIT</DescriptionListItem>
          <DescriptionListItem term="Policy that applied">
            default-block-critical{" "}
            <Chip variant="scoped" label="tenant">
              platform-team
            </Chip>
          </DescriptionListItem>
          <DescriptionListItem term="Upstream timeout">
            60 s{" "}
            {/* Scaffold: the specimen draws a plain chip (no lock glyph) and an Override action; both are the consumer's (CHP-05). */}
            <Chip>Inherited from Organization</Chip>{" "}
            <Button variant="ghost">Override</Button>
          </DescriptionListItem>
          <DescriptionListItem term="Notes" />
        </DescriptionListGroup>
      </DescriptionList>
    </div>
  );
}

// Scaffold: the specimen forces hover and focus by class; here the second control really has focus and the
// harness hovers the first.
function CompactTokens() {
  const root = useRef<HTMLDivElement>(null);
  useEffect(() => {
    const buttons = root.current?.querySelectorAll("button") ?? [];
    buttons[0]?.setAttribute("data-visual-target", "");
    (buttons[1] as HTMLElement | undefined)?.focus();
  }, []);
  return (
    <div ref={root} className="w-full min-w-0">
      <DescriptionList density="compact" aria-label="Token facts">
        <DescriptionListItem term="Name">ci-deploy</DescriptionListItem>
        <DescriptionListItem
          term="Prefix"
          mono
          copy={{ value: "kt_9f2c", label: "Copy digest" }}
        >
          kt_9f2c
        </DescriptionListItem>
        <DescriptionListItem
          term="Prefix (focus)"
          mono
          copy={{ value: "kt_9f2c", label: "Copy digest" }}
        >
          kt_9f2c
        </DescriptionListItem>
        <DescriptionListItem term="Scope">
          <Chip mono>upstreams:read</Chip>
          <Chip mono>governance:read</Chip>
        </DescriptionListItem>
        <DescriptionListItem term="Expires">
          <VerdictPill
            variant="attention"
            verdict="quarantined"
            label="in 3 days"
            glyph={<Icon name="clock" size={12} />}
          />
        </DescriptionListItem>
        <DescriptionListItem term="Last used">
          <time title="2026-09-29 13:48 UTC">14m ago</time>
        </DescriptionListItem>
      </DescriptionList>
    </div>
  );
}

export const states = defineStates([
  {
    id: "inline-comfortable",
    label: "inline, comfortable (package sidebar)",
    mask: MASK,
    widths: WIDTHS,
    render: () => <Sidebar />,
  },
  {
    id: "compact-copy-hover-focus",
    label: "compact, copy hover and focus",
    widths: WIDTHS,
    mask: MASK,
    knownSpecDefect: {
      pixels: 53208,
      pixelsByCase: {
        light: { 360: 45953, 840: 53208, 1280: 42964 },
        dark: { 360: 45795, 840: 53049, 1280: 42806 },
      },
      allowSizeMismatch: true,
      specSelector: '.x-data1-dl[data-density="compact"] .x-data1-dr',
      reason:
        "The specimen compact rows stay inline at any width: .x-data1-dl[data-density=compact] .x-data1-dr (0,3,0) outranks the container rule that stacks under 480 (0,2,0), against DSC-05. The real list stacks, so heights differ.",
    },
    interaction: "hover",
    render: () => <CompactTokens />,
  },
  {
    id: "stacked-360",
    label: "stacked at 360px container",
    mask: MASK,
    widths: WIDTHS,
    render: () => (
      <div className="w-[min(360px,100%)] min-w-0">
        <DescriptionList>
          <DescriptionListItem term="Upstream">npmjs</DescriptionListItem>
          <DescriptionListItem
            term="Digest"
            mono
            truncate="middle"
            copy={{ value: DIGEST, label: "Copy digest" }}
          >
            {DIGEST}
          </DescriptionListItem>
          <DescriptionListItem term="Size">1.4 MB</DescriptionListItem>
        </DescriptionList>
      </div>
    ),
  },
  {
    id: "grid",
    label: "grid variant (row detail)",
    mask: MASK,
    widths: WIDTHS,
    render: () => (
      <div className="w-full min-w-0">
        <DescriptionList variant="grid" aria-label="Row detail">
          <DescriptionListItem term="Digest" mono truncate="middle">
            {DIGEST}
          </DescriptionListItem>
          <DescriptionListItem term="Size">1.4 MB</DescriptionListItem>
          <DescriptionListItem term="Package license">MIT</DescriptionListItem>
        </DescriptionList>
      </div>
    ),
  },
  {
    id: "loading",
    label: "loading",
    mask: MASK,
    // Specimen .x-data1-sk::after draws a shimmer gradient on the bars; SKL-04 forbids it (static bars).
    knownSpecDefect: {
      pixels: 1725,
      pixelsByTheme: { light: 1235 },
      reason:
        "The specimen draws a shimmer gradient over each skeleton bar; skeleton (SKL-04) is static, so only the gradient pixels differ.",
      specSelector: ".x-data1-sk::after",
    },
    widths: WIDTHS,
    render: () => (
      <div className="w-full min-w-0">
        <DescriptionList status="loading">
          <DescriptionListItem term="Upstream">npmjs</DescriptionListItem>
          <DescriptionListItem term="Size">1.4 MB</DescriptionListItem>
          <DescriptionListItem term="Package license">MIT</DescriptionListItem>
        </DescriptionList>
      </div>
    ),
  },
  {
    // No specimen cell: the `inherited` prop, the secret prefix and help text (Vitest and browser cases open it).
    id: "secret-inherited-help",
    label: "secret prefix, inherited prop and help",
    visual: false,
    render: () => (
      <div className="w-full min-w-0">
        <DescriptionList aria-label="Token">
          <DescriptionListItem term="Prefix" secret={{ prefix: "kt_9f2c" }} />
          <DescriptionListItem
            term="Upstream timeout"
            inherited
            help="Applies to every upstream."
          >
            60 s
          </DescriptionListItem>
        </DescriptionList>
      </div>
    ),
  },
  {
    // No specimen cell: a long consequence text must wrap, never truncate (DSC-03, G-69).
    id: "long-description",
    label: "long description wraps",
    visual: false,
    render: () => (
      <div className="w-full min-w-0">
        <DescriptionList aria-label="Decision">
          <DescriptionListItem term="Reason">
            Blocked, fixed in 4.17.21: lodash-es 4.17.20 has a prototype
            pollution advisory (GHSA-35jh-r3h4-6jhm, critical) that the
            Organization policy blocks until the upgrade lands.
          </DescriptionListItem>
        </DescriptionList>
      </div>
    ),
  },
]);
