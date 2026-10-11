import { Badge } from "@/components/badge";
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuRowActionsTrigger,
  DropdownMenuSeparator,
} from "@/components/dropdown-menu";
import { Icon } from "@/components/icon";
import { Link } from "@/components/link";
import type { TableColumn } from "@/components/table";
import { EMPTY_VALUE } from "@/hooks";

import { Timestamp } from "../../../lib/timestamp";
import type {
  TrustPolicy,
  WorkloadProvider,
} from "../../../lib/types-workload-identity";
import { patternKind, providerName } from "./workload-identity-model";
import type { WorkloadIdentityMessages } from "./workload-identity.messages";

/** Why an action is unavailable for one policy, or nothing when it is. */
export interface RowGates {
  edit: string | undefined;
  delete: string | undefined;
}

export interface ColumnOptions {
  /** The section's copy: this builder isn't a component, so it can't call the hook. */
  messages: WorkloadIdentityMessages;
  providers: readonly WorkloadProvider[] | undefined;
  zone: string;
  gates: (row: TrustPolicy) => RowGates;
  onOpen: (row: TrustPolicy) => void;
  onEdit: (row: TrustPolicy) => void;
  onDelete: (row: TrustPolicy) => void;
}

const isPlainClick = (event: {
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

const reason = (why: string | undefined) =>
  why ? { unavailable: { reason: why } } : {};

/** What a policy trusts of its repository, in words: the ref, and the environment when one is named. */
export function trustsLines(row: TrustPolicy, t: WorkloadIdentityMessages) {
  const ref =
    patternKind(row.ref) === "any"
      ? t.refAny
      : patternKind(row.ref) === "exact"
        ? t.refExact(row.ref)
        : t.refPattern(row.ref);
  return row.environment ? [ref, t.environmentOnly(row.environment)] : [ref];
}

/** The policy (repository and provider), what it trusts, who it runs as, what its token can do, and when it was added. */
export function policyColumns({
  messages: t,
  providers,
  zone,
  gates,
  onOpen,
  onEdit,
  onDelete,
}: ColumnOptions): readonly TableColumn<TrustPolicy>[] {
  return [
    {
      id: "policy",
      header: t.colPolicy,
      priority: 1,
      identity: true,
      sortable: true,
      sortValue: (row) => row.repository,
      minWidth: 220,
      cell: (row) => (
        <span className="flex min-w-0 flex-wrap items-center gap-x-2 gap-y-1">
          <Link
            href={`?wiPolicy=${encodeURIComponent(row.id)}`}
            truncate
            className="text-mono"
            onClick={(event) => {
              // A plain click opens the inspector in place; a modified one (new tab) follows the href.
              if (!isPlainClick(event)) return;
              event.preventDefault();
              onOpen(row);
            }}
          >
            {row.repository}
          </Link>
          <Badge>{providerName(providers, row.provider)}</Badge>
          {patternKind(row.repository) === "wildcard" ? (
            <Badge>{t.repositoryPatternTag}</Badge>
          ) : null}
          {row.service_principal_deleted ? <Badge>{t.deadTag}</Badge> : null}
        </span>
      ),
    },
    {
      id: "trusts",
      header: t.colTrusts,
      priority: 2,
      sortable: true,
      sortValue: (row) => trustsLines(row, t).join(" "),
      minWidth: 150,
      cell: (row) => (
        <span className="grid min-w-0 gap-0.5 text-small">
          {trustsLines(row, t).map((line) => (
            <span key={line} className="wrap-anywhere">
              {line}
            </span>
          ))}
        </span>
      ),
    },
    {
      id: "runs-as",
      header: t.colRunsAs,
      priority: 2,
      sortable: true,
      sortValue: (row) =>
        row.service_principal_deleted
          ? t.deletedPrincipal
          : row.service_principal_name,
      minWidth: 130,
      cell: (row) => (
        <span className="grid min-w-0 gap-0.5">
          <span className="wrap-anywhere">
            {row.service_principal_deleted
              ? t.deletedPrincipal
              : row.service_principal_name || EMPTY_VALUE}
          </span>
          <span className="text-small text-fg-muted wrap-anywhere">
            {row.tenant_name || EMPTY_VALUE}
          </span>
        </span>
      ),
    },
    {
      id: "access",
      header: t.colAccess,
      priority: 2,
      sortable: true,
      sortValue: (row) => row.permissions.length,
      minWidth: 120,
      cell: (row) => (
        <span className="grid gap-0.5 text-small">
          <span>{t.permissionCount(row.permissions.length)}</span>
          <span className="text-fg-muted">
            {row.registry_scope === "all"
              ? t.allRegistries
              : t.someRegistries(row.registry_ids.length)}
          </span>
        </span>
      ),
    },
    {
      id: "created",
      header: t.colCreated,
      priority: 3,
      sortable: true,
      sortValue: (row) => new Date(row.created_at),
      width: 160,
      cell: (row) => (
        <span className="grid gap-0.5 text-small">
          <Timestamp iso={row.created_at} timeZone={zone} format="date-long" />
          {row.created_by_email ? (
            <span className="text-fg-muted wrap-anywhere">
              {t.createdBy(row.created_by_email)}
            </span>
          ) : null}
        </span>
      ),
    },
    {
      id: "actions",
      header: t.colActions,
      kind: "actions",
      priority: 1,
      width: 56,
      cell: (row) => {
        const gate = gates(row);
        return (
          <DropdownMenu>
            <DropdownMenuRowActionsTrigger rowName={row.repository} />
            <DropdownMenuContent align="end">
              <DropdownMenuItem
                icon={<Icon name="list" size={16} />}
                onSelect={() => onOpen(row)}
              >
                {t.openDetails}
              </DropdownMenuItem>
              <DropdownMenuItem
                icon={<Icon name="edit" size={16} />}
                {...reason(gate.edit)}
                onSelect={() => onEdit(row)}
              >
                {t.editAction}
              </DropdownMenuItem>
              <DropdownMenuSeparator />
              <DropdownMenuItem
                variant="danger"
                icon={<Icon name="delete" size={16} />}
                {...reason(gate.delete)}
                onSelect={() => onDelete(row)}
              >
                {t.deleteAction}
              </DropdownMenuItem>
            </DropdownMenuContent>
          </DropdownMenu>
        );
      },
    },
  ];
}
