import { useEffect, useRef, type ReactNode } from "react";

import { defineStates } from "@/gallery/types";

import { Banner } from "./index";

// mask: the specimen draws glyphs with its stand-in sprite; production uses lucide (see icon.states.tsx).
// The busy slot of Button holds an invisible spinner: only visible glyphs are masked.
const MASK = [":not(.invisible) > svg.lucide"];
const WIDTHS = [360, 840, 1280];
const noop = () => undefined;

const LICENSE =
  "Your kurra license expires in 6 days. Renew it to keep Policies and Roles for organization acme.";

// Scaffolding: marks the action for the forced focus-visible (the specimen's .is-focus).
function FocusAction({ children }: { children: ReactNode }) {
  const ref = useRef<HTMLDivElement>(null);
  useEffect(() => {
    ref.current
      ?.querySelector('[data-slot="banner-action"] > *')
      ?.setAttribute("data-visual-target", "");
  }, []);
  return (
    <div ref={ref} className="w-full">
      {children}
    </div>
  );
}

export const states = defineStates([
  {
    id: "info-dismissible",
    label: "info, dismissible",
    mask: MASK,
    widths: WIDTHS,
    render: () => (
      <Banner
        tone="info"
        scope="Organization acme"
        title="Read-only"
        action={{ label: "View plan", onClick: noop }}
        onDismiss={noop}
        dismissName="read-only notice"
      >
        Usage & entitlements is read-only while an Organization admin updates
        the plan.
      </Banner>
    ),
  },
  {
    id: "warning-dismissible",
    label: "warning, dismissible",
    mask: MASK,
    widths: WIDTHS,
    render: () => (
      <Banner
        tone="warning"
        scope="Organization acme"
        action={{ label: "View kurra license", onClick: noop }}
        onDismiss={noop}
        dismissName="kurra license expiry"
      >
        {LICENSE}
      </Banner>
    ),
  },
  {
    id: "critical-not-dismissible",
    label: "critical, not dismissible",
    mask: MASK,
    widths: WIDTHS,
    render: () => (
      <Banner
        tone="error"
        scope="platform-team"
        action={{ label: "View usage", onClick: noop }}
      >
        Request quota reached for platform-team. Requests are limited until the
        quota resets.
      </Banner>
    ),
  },
  {
    id: "action-hover-and-focus-visible",
    label: "action hover and focus-visible",
    interaction: "focus-visible",
    mask: MASK,
    widths: WIDTHS,
    render: () => (
      <FocusAction>
        <Banner
          tone="warning"
          scope="Organization acme"
          action={{ label: "View kurra license", onClick: noop }}
          onDismiss={noop}
          dismissName="kurra license expiry"
        >
          Your kurra license expires in 6 days.
        </Banner>
      </FocusAction>
    ),
  },
  {
    id: "narrow-360-forced",
    label: "narrow 360 (forced): action under the text, full width",
    mask: MASK,
    widths: WIDTHS,
    render: () => (
      // Scaffolding for the specimen's .x-feedback-w360: a 360px column that is its own vp container.
      <div className="@container/vp w-[min(100%,360px)]">
        <Banner
          tone="warning"
          scope="Organization acme"
          action={{ label: "View kurra license", onClick: noop }}
          onDismiss={noop}
          dismissName="kurra license expiry"
        >
          Your kurra license expires in 6 days. Renew to keep Policies and
          Roles.
        </Banner>
      </div>
    ),
  },
  {
    id: "auto-reflows-at-480",
    label: "auto: reflows at 480 with the simulator",
    mask: MASK,
    widths: WIDTHS,
    render: () => (
      <Banner
        tone="warning"
        scope="Organization acme"
        action={{ label: "View kurra license", onClick: noop }}
        onDismiss={noop}
        dismissName="kurra license expiry"
      >
        {LICENSE}
      </Banner>
    ),
  },
  {
    id: "merged",
    label: 'merged: highest severity wins, "+1 more"',
    mask: MASK,
    widths: WIDTHS,
    render: () => (
      <Banner
        tone="warning"
        scope="Organization acme"
        more={{ count: 1, href: "#c-banner" }}
        action={{ label: "View kurra license", onClick: noop }}
        onDismiss={noop}
        dismissName="kurra license expiry"
      >
        Your kurra license expires in 6 days.
      </Banner>
    ),
  },
  {
    id: "tones-same-text",
    label: "tones with the same text",
    visual: false,
    render: () => (
      <div className="grid w-[760px] gap-3">
        <Banner
          scope="Organization acme"
          action={{ label: "View usage", onClick: noop }}
          onDismiss={noop}
          dismissName="quota notice"
        >
          Request quota reached. Requests are limited until the quota resets.
        </Banner>
        <Banner
          tone="warning"
          scope="Organization acme"
          action={{ label: "View usage", onClick: noop }}
          onDismiss={noop}
          dismissName="quota notice"
        >
          Request quota reached. Requests are limited until the quota resets.
        </Banner>
        <Banner
          tone="error"
          scope="Organization acme"
          action={{ label: "View usage", onClick: noop }}
        >
          Request quota reached. Requests are limited until the quota resets.
        </Banner>
      </div>
    ),
  },
  {
    id: "merged-link",
    label: "merged with a link",
    visual: false,
    render: () => (
      <Banner
        tone="warning"
        scope="Organization acme"
        more={{ count: 1, href: "#c-banner" }}
      >
        Your kurra license expires in 6 days.
      </Banner>
    ),
  },
]);
