import { useId, type ReactNode } from "react";

import { Badge } from "@/components/badge";
import { EmptyState } from "@/components/empty-state";
import { List, ListGroup, ListItem } from "@/components/list";
import { SearchField } from "@/components/search-field";

import type { RoleRecord } from "../../lib/types-roles";
import { matchesRole, roleUsage, sortRoles } from "./roles-model";
import { useRolesMessages } from "./roles.messages";
import { useDraft } from "./use-draft";

export interface RoleListProps {
  roles: readonly RoleRecord[];
  query: string;
  onQueryChange: (query: string) => void;
  selectedId: string | undefined;
  onSelect: (id: string) => void;
  /** Offered in the empty custom group; absent when the person cannot write, and the button says why. */
  onCreate?: () => void;
  /** Why Create is unavailable without `onCreate`. */
  createUnavailableReason?: ReactNode;
  /** The plan has no custom roles: the page says so, so the empty-custom line is left out. */
  customLocked?: boolean;
}

/** The selected id when it is one of `rows`, else nothing: each group is its own list, so it only marks its own row. */
const selectedIn = (rows: readonly RoleRecord[], id: string | undefined) =>
  id && rows.some((r) => r.id === id) ? [id] : [];

/** The master list: a search, then System roles and Custom roles as two lists of their own, each with a tag and a one-line summary per row. */
export function RoleList({
  roles,
  query,
  onQueryChange,
  selectedId,
  onSelect,
  onCreate,
  createUnavailableReason,
  customLocked = false,
}: RoleListProps) {
  const t = useRolesMessages();
  const [draft, setDraft] = useDraft(query);
  const { system, custom } = sortRoles(roles);
  const filter = (rows: RoleRecord[]) =>
    rows.filter((r) =>
      matchesRole(r, query, [t.roleName(r), t.systemBlurb(r.name)]),
    );
  const systemShown = filter(system);
  const customShown = filter(custom);
  const total = systemShown.length + customShown.length;
  const searching = query.trim() !== "";
  const emptyCustom = !searching && custom.length === 0 && !customLocked;
  const emptyId = useId();

  const row = (r: RoleRecord) => {
    const { members } = roleUsage(r);
    return (
      <ListItem
        key={r.id}
        id={r.id}
        secondary={[
          t.permissionCount(r.permissions.length),
          members === undefined ? null : t.memberCount(members),
        ]
          .filter(Boolean)
          .join(" · ")}
        onSelect={() => onSelect(r.id)}
      >
        <span className="flex w-full items-center justify-between gap-2">
          <span className="min-w-0 truncate">{t.roleName(r)}</span>
          <Badge>{r.is_system ? t.systemTag : t.customTag}</Badge>
        </span>
      </ListItem>
    );
  };

  return (
    <div data-slot="role-list" className="grid min-w-0 content-start gap-3">
      <SearchField
        aria-label={t.searchLabel}
        placeholder={t.searchPlaceholder}
        query={draft}
        onQueryChange={setDraft}
        onCommit={onQueryChange}
        shortcut={false}
        resultCount={searching ? total : null}
      />
      {total === 0 ? (
        <EmptyState
          variant="no-results"
          size="sm"
          level={2}
          title={t.noRoleMatchTitle}
          description={t.noRoleMatchDescription}
          action={{ label: t.clearSearch, onSelect: () => onQueryChange("") }}
        />
      ) : (
        <>
          {systemShown.length > 0 ? (
            <List
              aria-label={t.systemGroup}
              selectionMode="single"
              selected={selectedIn(systemShown, selectedId)}
              onSelectedChange={(ids) => {
                if (ids[0]) onSelect(ids[0]);
              }}
            >
              <ListGroup label={t.systemGroup}>
                {systemShown.map(row)}
              </ListGroup>
            </List>
          ) : null}
          {customShown.length === 0 && emptyCustom ? (
            // The group stays in place, empty, so the way to add one sits where custom roles will be.
            <section
              aria-labelledby={emptyId}
              data-slot="role-list-custom-empty"
              className="overflow-clip rounded-panel border border-border-default bg-bg-surface"
            >
              <h3
                id={emptyId}
                className="m-0 border-b border-border-default px-4 py-2 text-small font-normal text-fg-muted"
              >
                {t.customGroup}
              </h3>
              <EmptyState
                size="sm"
                level={4}
                icon="section-access"
                // The box is the border; the header's Create role is the primary (EMP-02).
                className="rounded-none border-0"
                title={t.noCustomRoles}
                description={t.noCustomRolesDescription}
                action={{
                  label: t.noCustomRolesAction,
                  onSelect: () => onCreate?.(),
                  secondary: true,
                  ...(onCreate
                    ? {}
                    : { unavailable: { reason: createUnavailableReason } }),
                }}
              />
            </section>
          ) : null}
          {customShown.length > 0 ? (
            <List
              aria-label={t.customGroup}
              selectionMode="single"
              selected={selectedIn(customShown, selectedId)}
              onSelectedChange={(ids) => {
                if (ids[0]) onSelect(ids[0]);
              }}
            >
              <ListGroup label={t.customGroup}>
                {customShown.map(row)}
              </ListGroup>
            </List>
          ) : null}
        </>
      )}
    </div>
  );
}
