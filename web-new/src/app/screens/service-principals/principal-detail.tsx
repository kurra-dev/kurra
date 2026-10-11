import { useState, type ReactNode } from "react";

import { Badge } from "@/components/badge";
import { Button } from "@/components/button";
import { Chip } from "@/components/chip-scoped-label";
import { ConfirmDialog } from "@/components/confirm-dialog";
import {
  DescriptionList,
  DescriptionListItem,
} from "@/components/description-list";
import { Icon } from "@/components/icon";
import { InlineAlert } from "@/components/inline-alert";
import {
  PageHeaderActions,
  PageHeaderBadges,
  PageHeaderDescription,
  PageHeaderTitle,
  type PageHeaderAction,
  type PageHeaderOverflowItem,
} from "@/components/page-header";
import { Table, type TableColumn } from "@/components/table";
import { useToast } from "@/components/toast";

import { useApiErrorCopy } from "../../lib/api-error-copy";
import {
  useRevokeServicePrincipalToken,
  type useServicePrincipalTokens,
} from "../../lib/queries/service-principals";
import { Timestamp } from "../../lib/timestamp";
import type {
  ServicePrincipal,
  ServicePrincipalToken,
} from "../../lib/types-service-principals";
import { useAccountMessages } from "../account/account.messages";
import { BOUNDED } from "../account/bounded";
import { expiryState } from "../account/expiry";
import { Section } from "../account/section";
import { TokenScopeDetail } from "../account/token-scope-detail";
import { useTokenMessages } from "../account/tokens.messages";
import { RoleName } from "./role-name";
import {
  useRoleName,
  useServicePrincipalsMessages,
  type ServicePrincipalsMessages,
} from "./service-principals.messages";

export interface PrincipalDetailProps {
  principal: ServicePrincipal;
  tenantId: string;
  tenantName: string;
  zone: string;
  canWrite: boolean;
  /** The Roles page's address for a role by name; undefined when the roles couldn't be read (plain text then). */
  roleHref: (role: string) => string | undefined;
  tokens: ReturnType<typeof useServicePrincipalTokens>;
  onCreateToken: () => void;
  onToggle: () => void;
}

export interface DetailActionsProps {
  principal: ServicePrincipal;
  canWrite: boolean;
  messages: ServicePrincipalsMessages;
  onEdit: () => void;
  onToggle: () => void;
  onDelete: () => void;
}

/**
 * The header actions of one principal, always at the header's right: Edit, then the overflow with Turn off or on and
 * Delete. Create token lives in the Tokens section. A function, not a component: the page header finds its parts among
 * its direct children, so a wrapper component would drop them into the header's body.
 */
export function detailActions({
  principal,
  canWrite,
  messages: t,
  onEdit,
  onToggle,
  onDelete,
}: DetailActionsProps): ReactNode {
  const gate = canWrite ? {} : { unavailable: { reason: t.needsWrite } };
  const edit: PageHeaderAction = {
    id: "edit",
    label: t.editAction,
    onSelect: onEdit,
    ...gate,
  };
  const overflow: PageHeaderOverflowItem[] = [
    {
      id: "toggle",
      label: principal.disabled ? t.turnOnAction : t.turnOffAction,
      onSelect: onToggle,
      ...gate,
    },
    {
      id: "delete",
      label: t.deleteAction,
      onSelect: onDelete,
      danger: true,
      ...gate,
    },
  ];
  return (
    <PageHeaderActions key="actions" secondary={[edit]} overflow={overflow} />
  );
}

/** The header's title, status and description for one principal (a function: see `detailActions`). */
export function detailHeading(
  principal: ServicePrincipal,
  t: ServicePrincipalsMessages,
): ReactNode[] {
  return [
    <PageHeaderTitle key="title">{principal.name}</PageHeaderTitle>,
    <PageHeaderBadges
      key="badges"
      chips={[
        principal.disabled ? (
          <Badge key="status" variant="outline">
            {t.statusOff}
          </Badge>
        ) : (
          <Badge key="status">{t.statusActive}</Badge>
        ),
      ]}
    />,
    principal.description ? (
      <PageHeaderDescription key="description">
        {principal.description}
      </PageHeaderDescription>
    ) : null,
  ];
}

/** One principal: its facts, then its tokens with Revoke. Creating a token is a page of its own. */
export function PrincipalDetail({
  principal,
  tenantId,
  tenantName,
  zone,
  canWrite,
  roleHref,
  tokens,
  onCreateToken,
  onToggle,
}: PrincipalDetailProps) {
  const t = useServicePrincipalsMessages();
  const account = useAccountMessages();
  const access = useTokenMessages();
  const apiCopy = useApiErrorCopy();
  const roleName = useRoleName();
  const toast = useToast();
  const revoke = useRevokeServicePrincipalToken(tenantId, principal.id);
  const [revoking, setRevoking] = useState<ServicePrincipalToken | null>(null);
  const [revokeError, setRevokeError] = useState<ReactNode>(null);

  const rows = tokens.data?.pages.flatMap((p) => p.data) ?? [];
  const status = tokens.isError
    ? "error"
    : tokens.isPending
      ? "loading"
      : "ready";

  const columns: readonly TableColumn<ServicePrincipalToken>[] = [
    {
      id: "name",
      header: account.colName,
      priority: 1,
      identity: true,
      sortable: true,
      sortValue: (r) => r.name,
      minWidth: 160,
      cell: (r) => r.name,
    },
    {
      id: "scope",
      header: access.colScope,
      priority: 2,
      sortable: true,
      sortValue: (r) => r.scope.permissions.length,
      minWidth: 200,
      cell: (r) =>
        r.scope.registry_scope === "selected"
          ? access.accessSelected(
              r.scope.permissions.length,
              r.scope.registry_ids.length,
            )
          : access.accessAll(r.scope.permissions.length),
    },
    {
      id: "created",
      header: account.colCreated,
      priority: 2,
      sortable: true,
      sortValue: (r) => new Date(r.created_at),
      width: 200,
      cell: (r) => (
        <Timestamp iso={r.created_at} timeZone={zone} format="datetime-short" />
      ),
    },
    {
      id: "last-used",
      header: account.colLastUsed,
      priority: 2,
      sortable: true,
      sortValue: (r) => (r.last_used_at ? new Date(r.last_used_at) : null),
      width: 200,
      cell: (r) =>
        r.last_used_at ? (
          <Timestamp
            iso={r.last_used_at}
            timeZone={zone}
            format="datetime-short"
          />
        ) : (
          account.never
        ),
    },
    {
      id: "expires",
      header: account.colExpires,
      priority: 2,
      sortable: true,
      sortValue: (r) => (r.expires_at ? new Date(r.expires_at) : null),
      width: 200,
      cell: (r) => {
        if (!r.expires_at) return account.noExpiry;
        const state = expiryState(r.expires_at, Date.now());
        // The badge keeps its width; the timestamp truncates, with the full value in its tooltip.
        return (
          <span className="inline-flex min-w-0 items-center gap-2">
            <Timestamp
              iso={r.expires_at}
              timeZone={zone}
              format="datetime-short"
            />
            {state ? (
              <Badge className="shrink-0">
                {state === "expired" ? account.expired : account.expiresSoon}
              </Badge>
            ) : null}
          </span>
        );
      },
    },
    {
      id: "actions",
      header: account.colActions,
      kind: "actions",
      priority: 1,
      width: 80,
      cell: (r) => (
        <Button
          variant="ghost"
          aria-label={account.revokeName(r.name)}
          {...(canWrite ? {} : { unavailable: { reason: t.needsWrite } })}
          onClick={() => {
            setRevokeError(null);
            setRevoking(r);
          }}
        >
          {account.revoke}
        </Button>
      ),
    },
  ];

  return (
    <>
      {principal.disabled ? (
        <InlineAlert
          tone="warning"
          {...(canWrite
            ? { action: { label: t.turnOnAction, onClick: onToggle } }
            : {})}
        >
          {t.offNotice}
        </InlineAlert>
      ) : null}
      <DescriptionList variant="grid">
        <DescriptionListItem term={t.factRole}>
          <RoleName
            label={roleName(principal.role)}
            href={roleHref(principal.role)}
          />
        </DescriptionListItem>
        <DescriptionListItem term={t.factStatus}>
          {principal.disabled ? t.statusOff : t.statusActive}
        </DescriptionListItem>
        <DescriptionListItem term={t.factTokens}>
          {t.tokenCount(principal.token_count)}
        </DescriptionListItem>
        <DescriptionListItem term={t.factCreated}>
          <Timestamp iso={principal.created_at} timeZone={zone} />
        </DescriptionListItem>
        {principal.disabled && principal.disabled_at ? (
          <DescriptionListItem term={t.factTurnedOff}>
            <Timestamp iso={principal.disabled_at} timeZone={zone} />
          </DescriptionListItem>
        ) : null}
        <DescriptionListItem
          term={t.factId}
          mono
          copy={{ value: principal.id, label: t.copyId }}
        >
          {principal.id}
        </DescriptionListItem>
      </DescriptionList>

      <Section
        id="tokens"
        title={t.tokensHeading}
        description={t.tokensDescription}
        action={{
          id: "create-token",
          label: t.createToken,
          leading: <Icon name="plus" size={16} />,
          onSelect: onCreateToken,
          ...(!canWrite
            ? { unavailableReason: t.needsWrite }
            : principal.disabled
              ? { unavailableReason: t.createTokenOff }
              : {}),
        }}
      >
        <Table
          variant="registry"
          aria-label={t.tokensTableLabel(principal.name)}
          columns={columns}
          rows={rows}
          clientSort
          getRowLabel={(r) => r.name}
          renderDetail={(r) => (
            <TokenScopeDetail scope={r.scope} tenantId={tenantId} />
          )}
          detailToggle="always"
          {...(status === "error"
            ? {
                status,
                error: {
                  message: t.tokensLoadFailed(apiCopy(tokens.error).reason),
                  onRetry: () => void tokens.refetch(),
                },
              }
            : { status })}
          scroll="self"
          className={BOUNDED}
          empty={
            canWrite && !principal.disabled
              ? {
                  variant: "no-data",
                  title: t.tokensEmptyTitle,
                  description: t.tokensEmptyDescription,
                  action: { label: t.createToken, onSelect: onCreateToken },
                }
              : {
                  variant: "no-data",
                  title: t.tokensEmptyTitle,
                  description: canWrite
                    ? t.createTokenOff
                    : t.tokensEmptyNoWrite,
                }
          }
          footer={
            tokens.hasNextPage ? (
              <div className="flex justify-center p-3">
                <Button
                  loading={tokens.isFetchingNextPage}
                  onClick={() => void tokens.fetchNextPage()}
                >
                  {t.loadMore}
                </Button>
              </div>
            ) : undefined
          }
        />
      </Section>

      {revoking ? (
        <ConfirmDialog
          open
          onOpenChange={(open) => {
            if (!open) setRevoking(null);
          }}
          title={account.revokeTokenTitle}
          scope={<Chip>{t.scope(tenantName)}</Chip>}
          effect={t.revokeEffect(revoking.name)}
          clientImpact={account.revokeTokenClientImpact}
          confirmLabel={account.revokeTokenConfirm}
          target={{ kind: "single", name: revoking.name }}
          impact={{
            tenantCount: 1,
            cachedItemCount: 0,
            credentialLastUsedAt: revoking.last_used_at ?? null,
          }}
          error={
            revokeError ? (
              <InlineAlert tone="error" insertion="dynamic">
                {revokeError}
              </InlineAlert>
            ) : null
          }
          onError={(error) =>
            setRevokeError(
              account.tokenRevokeFailed(revoking.name, apiCopy(error).reason),
            )
          }
          onConfirm={async () => {
            await revoke.mutateAsync(revoking.id);
            toast.success(account.tokenRevoked(revoking.name));
          }}
        />
      ) : null}
    </>
  );
}
