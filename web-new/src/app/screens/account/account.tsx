import { useLayoutEffect } from "react";

import { resolveZone } from "@/components/datetime-picker";
import { AnchorNav } from "@/components/anchor-nav";
import {
  PageHeader,
  PageHeaderDescription,
  PageHeaderTitle,
} from "@/components/page-header";

import { useTimeZonePreference } from "../../lib/use-time-zone";
import { useAccountMessages } from "./account.messages";
import { Appearance } from "./appearance";
import { InvitationsSection } from "./invitations";
import { MyActivitySection } from "./my-activity";
import { Profile } from "./profile";
import { Section } from "./section";
import { SessionsSection } from "./sessions";
import { TokensSection } from "./tokens";

const ROUTE_KEY = "account";

/**
 * The signed-in person's own account: profile, appearance, personal tokens, browser sessions and recent activity.
 * One long page with a right-hand section list (anchor-nav) rather than tabs: the sections are short, none is a
 * form, and every one is reachable by its heading. Nothing here needs a permission: every route it calls is
 * self service. See ./README.md.
 */
export function Account() {
  const t = useAccountMessages();
  const SECTIONS = [
    { id: "profile", label: t.sectionProfile },
    { id: "invitations", label: t.sectionInvitations },
    { id: "appearance", label: t.sectionAppearance },
    { id: "tokens", label: t.sectionTokens },
    { id: "sessions", label: t.sectionSessions },
    { id: "activity", label: t.sectionActivity },
  ] as const;
  const [zone, setZone] = useTimeZonePreference();
  const iana = resolveZone(zone);

  // Before the header's own effect checks the title (PGH-05).
  useLayoutEffect(() => {
    const previous = document.title;
    document.title = t.documentTitle;
    return () => {
      document.title = previous;
    };
  }, [t.documentTitle]);

  return (
    <div data-slot="account" className="flex min-w-0 flex-col gap-4 pb-24">
      <PageHeader variant="list" routeKey={ROUTE_KEY}>
        <PageHeaderTitle>{t.pageTitle}</PageHeaderTitle>
        <PageHeaderDescription>{t.description}</PageHeaderDescription>
      </PageHeader>

      <div className="grid min-w-0 items-start gap-6 @cq-lg/vp:grid-cols-[minmax(0,1fr)_var(--anchor-w)] @cq-lg/vp:gap-8">
        <div className="self-stretch @cq-lg/vp:order-2">
          <AnchorNav
            // Below whatever is stuck above it (the top bar, and the condensed page header once it shows), with a gap.
            className="top-[calc(var(--x-sticky-stack-h,var(--topbar-h,0px))+var(--space-4))] max-h-[calc(100dvh-var(--x-sticky-stack-h,var(--topbar-h,0px))-var(--space-8))]"
            items={[
              SECTIONS[0],
              SECTIONS[1],
              SECTIONS[2],
              SECTIONS[3],
              SECTIONS[4],
              SECTIONS[5],
            ]}
          />
        </div>
        <div className="grid min-w-0 gap-2 @cq-lg/vp:order-1">
          <Section id="profile" title={t.sectionProfile}>
            <Profile />
          </Section>
          <InvitationsSection zone={iana} />
          <Section id="appearance" title={t.sectionAppearance}>
            <Appearance zone={zone} onZoneChange={setZone} />
          </Section>
          <TokensSection zone={iana} />
          <SessionsSection zone={iana} />
          <MyActivitySection
            zone={iana}
            zonePreference={zone}
            onZoneChange={setZone}
          />
        </div>
      </div>
    </div>
  );
}
