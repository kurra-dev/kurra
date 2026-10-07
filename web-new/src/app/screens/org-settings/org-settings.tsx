import {
  useCallback,
  useEffect,
  useLayoutEffect,
  useMemo,
  useState,
} from "react";
import { i18n } from "@lingui/core";
import { useLingui } from "@lingui/react/macro";

import { AnchorNav, type AnchorNavProps } from "@/components/anchor-nav";
import { EmptyState } from "@/components/empty-state";
import { InlineAlert } from "@/components/inline-alert";
import {
  PageHeader,
  PageHeaderDescription,
  PageHeaderTitle,
} from "@/components/page-header";

import { useAuth } from "../../lib/auth";
import { useEntitlements } from "../../lib/queries/shell";
import {
  ORG_SETTINGS_ROUTE_KEY,
  useOrgSettingsMessages,
} from "./org-settings.messages";
import { Section } from "./section";
import {
  resolveSections,
  type NavigationBlockerState,
  type OrgSettingsSearch,
  type OrgSettingsSearchChange,
  type OrgSettingsSection,
  type ResolvedSection,
} from "./section-access";
import { ORG_SETTINGS_SECTIONS } from "./sections";

export const ORG_SETTINGS_READ = "org_settings:read";
export const ORG_SETTINGS_WRITE = "org_settings:write";

export interface OrgSettingsProps {
  /** The router's blocker: leaving the page with unsaved changes asks first. */
  navigationBlocker?: NavigationBlockerState;
  /** The sections to draw. Defaults to the registry; a test passes its own. */
  sections?: readonly OrgSettingsSection[];
  /** The URL's params, handed to every section for its overlays. */
  search?: OrgSettingsSearch;
  onSearchChange?: OrgSettingsSearchChange;
}

const NO_SEARCH: OrgSettingsSearch = {};
const IGNORE_SEARCH: OrgSettingsSearchChange = () => {};

/**
 * Organization > Settings: one page of sections with a right-hand section list (no tabs). Which sections exist, in
 * what order and what each needs comes from the registry (./sections.ts): a section the person may not read is left
 * out, one the plan lacks stays as a locked state, one the edition can't offer is replaced by a note. Everything on
 * the page is read-only for a person without org_settings:write. See ./README.md.
 */
export function OrgSettings({
  navigationBlocker,
  sections = ORG_SETTINGS_SECTIONS,
  search = NO_SEARCH,
  onSearchChange = IGNORE_SEARCH,
}: OrgSettingsProps) {
  const t = useOrgSettingsMessages();
  const { me } = useAuth();
  // Re-resolve the registry's message descriptors when the language changes.
  const { i18n: lingui } = useLingui();
  const orgId = me.organization.id;
  const canRead = me.permissions.includes(ORG_SETTINGS_READ);
  const canWrite = me.permissions.includes(ORG_SETTINGS_WRITE);
  const entitlements = useEntitlements(orgId);

  useLayoutEffect(() => {
    const previous = document.title;
    document.title = t.documentTitle;
    return () => {
      document.title = previous;
    };
  }, [t.documentTitle]);

  const resolved = useMemo(
    () =>
      resolveSections(sections, {
        permissions: me.permissions,
        entitlements: entitlements.data,
      }),
    [sections, me.permissions, entitlements.data],
  );
  const shown = resolved.filter(
    (r) => r.status === "ready" || r.status === "locked",
  );
  const unavailable = resolved.filter(
    (r) => r.status === "edition-unavailable",
  );
  const label = useCallback(
    (section: OrgSettingsSection) => i18n._(section.label),
    // eslint-disable-next-line react-hooks/exhaustive-deps -- the active locale changes what `i18n._` answers
    [lingui.locale],
  );

  // One guard for every section: a section reports whether it has unsaved changes, and a navigation the router blocked
  // goes straight through when none has (the dirty ones open their own inline guard).
  const [dirty, setDirty] = useState<ReadonlySet<string>>(new Set());
  const report = useCallback((id: string, isDirty: boolean) => {
    setDirty((current) => {
      if (current.has(id) === isDirty) return current;
      const next = new Set(current);
      if (isDirty) next.add(id);
      else next.delete(id);
      return next;
    });
  }, []);
  const blocked = navigationBlocker?.state === "blocked";
  useEffect(() => {
    if (blocked && dirty.size === 0) navigationBlocker?.proceed?.();
  }, [blocked, dirty, navigationBlocker]);

  const header = (
    <PageHeader variant="list" routeKey={ORG_SETTINGS_ROUTE_KEY}>
      <PageHeaderTitle>{t.pageTitle}</PageHeaderTitle>
      <PageHeaderDescription>{t.description}</PageHeaderDescription>
    </PageHeader>
  );

  if (!canRead) {
    return (
      <div data-slot="org-settings" className="flex min-w-0 flex-col gap-4">
        {header}
        <EmptyState
          variant="no-permission"
          level={2}
          title={t.noAccessTitle}
          description={t.noAccessDescription}
        />
      </div>
    );
  }

  return (
    <div data-slot="org-settings" className="flex min-w-0 flex-col gap-4 pb-24">
      {header}
      {!canWrite ? (
        <InlineAlert tone="info">{t.readOnlyNote}</InlineAlert>
      ) : null}
      {unavailable.map(({ section }) => (
        <InlineAlert
          key={section.id}
          tone="info"
          data-slot="org-settings-edition-note"
          data-section={section.id}
        >
          {t.editionNote(
            label(section),
            t.editionName(entitlements.data?.edition ?? "oss"),
          )}
        </InlineAlert>
      ))}

      <div className="grid min-w-0 items-start gap-6 @cq-lg/vp:grid-cols-[minmax(0,1fr)_var(--anchor-w)] @cq-lg/vp:gap-8">
        <div className="self-stretch @cq-lg/vp:order-2">
          {shown.length > 0 ? (
            <AnchorNav
              // Below whatever is stuck above it (the top bar, and the condensed page header once it shows), with a gap.
              className="top-[calc(var(--x-sticky-stack-h,var(--topbar-h,0px))+var(--space-4))] max-h-[calc(100dvh-var(--x-sticky-stack-h,var(--topbar-h,0px))-var(--space-8))]"
              // The list counts 4 to 8 sections; the registry holds fewer until the access sections land.
              items={
                shown.map(({ section }) => ({
                  id: section.id,
                  label: label(section),
                })) as unknown as AnchorNavProps["items"]
              }
            />
          ) : null}
        </div>
        <div className="grid min-w-0 gap-2 @cq-lg/vp:order-1">
          {shown.map((entry) => (
            <SectionHost
              key={entry.section.id}
              entry={entry}
              label={label(entry.section)}
              description={i18n._(entry.section.description)}
              navigationBlocker={navigationBlocker}
              report={report}
              search={search}
              onSearchChange={onSearchChange}
            />
          ))}
        </div>
      </div>
    </div>
  );
}

function SectionHost({
  entry,
  label,
  description,
  navigationBlocker,
  report,
  search,
  onSearchChange,
}: {
  entry: ResolvedSection;
  label: string;
  description: string;
  navigationBlocker: NavigationBlockerState | undefined;
  report: (id: string, dirty: boolean) => void;
  search: OrgSettingsSearch;
  onSearchChange: OrgSettingsSearchChange;
}) {
  const t = useOrgSettingsMessages();
  const { section, status } = entry;
  const onDirtyChange = useCallback(
    (dirty: boolean) => report(section.id, dirty),
    [report, section.id],
  );
  const Body = section.component;
  const feature = section.lockedFeature ? i18n._(section.lockedFeature) : label;
  return (
    <Section id={section.id} title={label} description={description}>
      {status === "locked" ? (
        <EmptyState
          variant="locked"
          level={3}
          feature={feature}
          licenseNeed={t.lockedLicense}
          title={t.lockedTitle(feature)}
          description={t.lockedDescription(feature)}
          action={{
            label: t.lockedAction,
            href: `mailto:sales@kurra.dev?subject=${encodeURIComponent(t.lockedMailSubject(feature))}`,
          }}
        />
      ) : (
        <Body
          sectionId={section.id}
          navigationBlocker={navigationBlocker}
          onDirtyChange={onDirtyChange}
          search={search}
          onSearchChange={onSearchChange}
        />
      )}
    </Section>
  );
}
