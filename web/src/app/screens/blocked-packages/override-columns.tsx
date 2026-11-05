import { useMemo } from "react";

import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuRowActionsTrigger,
} from "@/components/dropdown-menu";
import { Icon } from "@/components/icon";
import { Link } from "@/components/link";
import type { TableColumn } from "@/components/table";

import { Timestamp } from "../../lib/timestamp";
import { ecosystemLabel } from "../package-browser/ecosystem-map";
import { EcosystemGlyphTile } from "../package-browser/ecosystems";
import { packageHref } from "./blocked-logic";
import { useBlockedMessages } from "./blocked-packages.messages";
import { HostedMark } from "./hosted-mark";
import { isAutomated, setByLabel, type OverrideRow } from "./override-state";
import { useOverrideMessages, type OverrideView } from "./overrides.messages";

export interface OverrideColumnOptions {
  view: OverrideView;
  zone: string;
  /** Makes the package a link to the package browser; a plain click calls this, a modified one follows the href. */
  onOpenHref: (href: string) => void;
  canWrite: boolean;
  /** Exceptions: remove this one. */
  onRemoveException: (row: OverrideRow) => void;
  /** Manual blocks: clear this one. */
  onClear: (row: OverrideRow) => void;
}

const PLAIN_CLICK = (event: {
  button: number;
  metaKey: boolean;
  ctrlKey: boolean;
  shiftKey: boolean;
  altKey: boolean;
}) =>
  event.button === 0 &&
  !event.metaKey &&
  !event.ctrlKey &&
  !event.shiftKey &&
  !event.altKey;

/** The package, with its version when the row covers one: the accessible target of a row action. */
const targetOf = (r: Pick<OverrideRow, "name" | "version">): string =>
  r.version ? `${r.name} ${r.version}` : r.name;

/** Columns for Exceptions (with checks covered, advisories and expiry) or Manual blocks. */
export function useOverrideColumns({
  view,
  zone,
  onOpenHref,
  canWrite,
  onRemoveException,
  onClear,
}: OverrideColumnOptions): readonly TableColumn<OverrideRow>[] {
  const t = useOverrideMessages();
  const b = useBlockedMessages();
  return useMemo<readonly TableColumn<OverrideRow>[]>(() => {
    const scopeLabel = (scope: OverrideRow["scope"]) => {
      switch (scope) {
        case "advisory":
          return b.exceptionScopeAdvisory;
        case "license":
          return b.exceptionScopeLicense;
        case "min_age":
          return b.exceptionScopeMinAge;
        case "reputation":
          return b.exceptionScopeReputation;
        case "signature":
          return b.exceptionScopeSignature;
        case "attestation":
          return b.exceptionScopeAttestation;
        default:
          return b.exceptionScopeAll;
      }
    };
    const advisoriesCell = (r: OverrideRow) => {
      if (r.scope !== "advisory") return t.noAdvisories;
      const ids = r.accepted_advisory_ids ?? [];
      return ids.length > 0 ? ids.join(", ") : t.anyAdvisory;
    };

    const columns: TableColumn<OverrideRow>[] = [
      {
        id: "package",
        header: b.colPackage,
        priority: 1,
        identity: true,
        mono: true,
        minWidth: 220,
        sortable: true,
        sortValue: (r) => r.name,
        cell: (r) => (
          <span className="inline-flex min-w-0 items-center gap-2">
            <EcosystemGlyphTile ecosystem={r.ecosystem} />
            <Link
              href={packageHref(r)}
              variant="identity"
              mono
              className="min-w-0 font-normal! wrap-anywhere"
              title={ecosystemLabel(r.ecosystem)}
              aria-label={b.openPackageLabel(targetOf(r))}
              onClick={(event) => {
                if (!PLAIN_CLICK(event)) return;
                event.preventDefault();
                onOpenHref(packageHref(r));
              }}
            >
              {r.name}
            </Link>
            {r.hosted ? <HostedMark label={b.hostedMark} /> : null}
          </span>
        ),
      },
      {
        id: "version",
        header: t.colVersion,
        priority: 1,
        mono: true,
        width: 130,
        sortable: true,
        // A row that covers every version has none and sorts last.
        sortValue: (r) => r.version || null,
        cell: (r) =>
          r.version || <span className="text-fg-muted">{t.allVersions}</span>,
      },
    ];
    if (view === "exceptions")
      columns.push(
        {
          id: "scope",
          header: t.colScope,
          priority: 2,
          minWidth: 190,
          sortable: true,
          sortValue: (r) => scopeLabel(r.scope),
          cell: (r) => scopeLabel(r.scope),
        },
        {
          id: "advisories",
          header: t.colAdvisories,
          priority: 3,
          mono: true,
          minWidth: 160,
          sortable: true,
          sortValue: advisoriesCell,
          cell: advisoriesCell,
        },
        {
          id: "expires",
          header: t.colExpires,
          priority: 2,
          width: 200,
          sortable: true,
          // An exception that never expires has no date and sorts last.
          sortValue: (r) => (r.expires_at ? new Date(r.expires_at) : null),
          cell: (r) =>
            r.expires_at ? (
              <Timestamp
                iso={r.expires_at}
                timeZone={zone}
                format="datetime-short"
              />
            ) : (
              <span className="text-fg-muted">{t.neverExpires}</span>
            ),
        },
      );
    columns.push(
      {
        id: "reason",
        header: t.colReason,
        priority: 2,
        minWidth: 200,
        sortable: true,
        sortValue: (r) => r.reason || null,
        cell: (r) =>
          r.reason ? (
            <span className="line-clamp-2 whitespace-pre-wrap break-words">
              {r.reason}
            </span>
          ) : (
            <span className="text-fg-muted">{t.noReason}</span>
          ),
      },
      {
        id: "set-by",
        header: t.colSetBy,
        priority: 3,
        minWidth: 140,
        sortable: true,
        sortValue: (r) => setByLabel(r) || null,
        cell: (r) => setByLabel(r) || t.notRecorded,
      },
      {
        id: "set-at",
        header: t.colSetAt,
        priority: 3,
        width: 200,
        sortable: true,
        sortValue: (r) => new Date(r.set_at),
        cell: (r) => (
          <Timestamp iso={r.set_at} timeZone={zone} format="datetime-short" />
        ),
      },
      {
        id: "actions",
        header: b.colActions,
        kind: "actions",
        priority: 1,
        width: 56,
        cell: (r) => (
          <DropdownMenu>
            <DropdownMenuRowActionsTrigger rowName={targetOf(r)} />
            <DropdownMenuContent align="end">
              <DropdownMenuItem
                icon={<Icon name="list" size={16} />}
                onSelect={() => onOpenHref(packageHref(r))}
              >
                {t.viewPackage}
              </DropdownMenuItem>
              {canWrite && view === "exceptions" ? (
                <DropdownMenuItem
                  icon={<Icon name="undo" size={16} />}
                  onSelect={() => onRemoveException(r)}
                >
                  {b.removeExceptionAction}
                </DropdownMenuItem>
              ) : null}
              {canWrite && view === "manual" && !isAutomated(r) ? (
                <DropdownMenuItem
                  icon={<Icon name="undo" size={16} />}
                  onSelect={() => onClear(r)}
                >
                  {t.clear}
                </DropdownMenuItem>
              ) : null}
            </DropdownMenuContent>
          </DropdownMenu>
        ),
      },
    );
    return columns;
  }, [t, b, view, zone, onOpenHref, canWrite, onRemoveException, onClear]);
}
