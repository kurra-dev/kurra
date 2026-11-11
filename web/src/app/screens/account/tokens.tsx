import { useState, type ReactNode } from "react";
import { Trans } from "@lingui/react/macro";

import { Badge } from "@/components/badge";
import { Button } from "@/components/button";
import { Chip } from "@/components/chip-scoped-label";
import { ConfirmDialog, ConfirmName } from "@/components/confirm-dialog";
import { Icon } from "@/components/icon";
import { InlineAlert } from "@/components/inline-alert";
import { Table, type TableColumn } from "@/components/table";
import { useToast } from "@/components/toast";

import { useApiErrorCopy } from "../../lib/api-error-copy";
import { useTenantMe } from "../../lib/auth";
import { useMyTokens, useRevokeMyToken } from "../../lib/queries/account";
import { OrganizationName } from "../../lib/tenant-name";
import { Timestamp } from "../../lib/timestamp";
import type { MyToken } from "../../lib/types-account";
import { useAccountMessages } from "./account.messages";
import { BOUNDED } from "./bounded";
import { expiryState } from "./expiry";
import { Section } from "./section";
import { TOKENS_SELF } from "./token-model";
import { TokenScopeDetail } from "./token-scope-detail";
import { useTokenMessages } from "./tokens.messages";

/** Personal tokens: list and revoke. Creating one is its own page (`onCreate` opens it), with tokens:self. */
export function TokensSection({
  zone,
  onCreate,
}: {
  zone: string;
  onCreate: () => void;
}) {
  const t = useAccountMessages();
  const access = useTokenMessages();
  const errorCopy = useApiErrorCopy();
  // Account draws this section only for a session with a tenant.
  const me = useTenantMe();
  const organization = me.organization.name;
  const toast = useToast();
  const tokens = useMyTokens();
  const revoke = useRevokeMyToken();
  // Listing and revoking are open to everyone; creating needs tokens:self.
  const canCreate = me.permissions.includes(TOKENS_SELF);
  const [revoking, setRevoking] = useState<MyToken | null>(null);
  const [revokeError, setRevokeError] = useState<ReactNode>(null);

  const tokenName = revoking?.name ?? "";

  const columns: readonly TableColumn<MyToken>[] = [
    {
      id: "name",
      header: t.colName,
      priority: 1,
      identity: true,
      minWidth: 160,
      sortable: true,
      sortValue: (r) => r.name,
      cell: (r) => r.name,
    },
    {
      id: "tenant",
      header: t.colTenant,
      priority: 2,
      minWidth: 120,
      sortable: true,
      sortValue: (r) => r.tenant_name,
      cell: (r) => r.tenant_name,
    },
    {
      id: "scope",
      header: access.colScope,
      priority: 2,
      minWidth: 200,
      sortable: true,
      sortValue: (r) => r.scope.permissions.length,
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
      header: t.colCreated,
      priority: 2,
      width: 200,
      sortable: true,
      sortValue: (r) => new Date(r.created_at),
      cell: (r) => <Timestamp iso={r.created_at} timeZone={zone} />,
    },
    {
      id: "last-used",
      header: t.colLastUsed,
      priority: 2,
      width: 200,
      sortable: true,
      sortValue: (r) => (r.last_used_at ? new Date(r.last_used_at) : null),
      cell: (r) =>
        r.last_used_at ? (
          <Timestamp iso={r.last_used_at} timeZone={zone} />
        ) : (
          t.never
        ),
    },
    {
      id: "expires",
      header: t.colExpires,
      priority: 2,
      width: 200,
      sortable: true,
      sortValue: (r) => (r.expires_at ? new Date(r.expires_at) : null),
      cell: (r) => {
        if (!r.expires_at) return t.noExpiry;
        const state = expiryState(r.expires_at, Date.now());
        // The badge keeps its width; the timestamp truncates, with the full value in its tooltip.
        return (
          <span className="inline-flex min-w-0 items-center gap-2">
            <Timestamp iso={r.expires_at} timeZone={zone} />
            {state ? (
              <Badge className="shrink-0">
                {state === "expired" ? t.expired : t.expiresSoon}
              </Badge>
            ) : null}
          </span>
        );
      },
    },
    {
      id: "actions",
      header: t.colActions,
      kind: "actions",
      priority: 1,
      width: 80,
      cell: (r) => (
        <Button
          variant="ghost"
          aria-label={t.revokeName(r.name)}
          onClick={() => {
            setRevokeError(null);
            setRevoking(r);
          }}
        >
          {t.revoke}
        </Button>
      ),
    },
  ];

  const status = tokens.isError
    ? "error"
    : tokens.isPending
      ? "loading"
      : "ready";

  return (
    <Section
      id="tokens"
      title={t.sectionTokens}
      description={
        <Trans
          id="account.tokens-description"
          comment="Description under the Personal tokens heading. The placeholder is the organization's name, shown emphasized. A tenant is a team or business unit inside the organization."
        >
          A personal token acts as you, with only the permissions you give it.
          This list shows your tokens in every tenant of the{" "}
          <OrganizationName>{organization}</OrganizationName> organization.
        </Trans>
      }
      action={{
        id: "create-token",
        label: t.createToken,
        leading: <Icon name="plus" size={16} />,
        onSelect: onCreate,
        ...(canCreate ? {} : { unavailableReason: access.createNeedsSelf }),
      }}
    >
      {canCreate ? null : (
        <InlineAlert tone="info">{access.selfMissing}</InlineAlert>
      )}
      <Table
        variant="registry"
        aria-label={t.tokensTableLabel}
        columns={columns}
        clientSort
        rows={tokens.data ?? []}
        getRowLabel={(r) => r.name}
        renderDetail={(r) => (
          <TokenScopeDetail
            scope={r.scope}
            tenantId={r.tenant_id}
            resolveNames={r.tenant_id === me.tenant.id}
          />
        )}
        detailToggle="always"
        {...(status === "error"
          ? {
              status,
              error: {
                message: (
                  <>
                    <b>{t.tokensErrorTitle}</b> {errorCopy(tokens.error).reason}
                  </>
                ),
                onRetry: () => void tokens.refetch(),
              },
            }
          : { status })}
        scroll="self"
        className={BOUNDED}
        empty={
          canCreate
            ? {
                variant: "no-data",
                title: t.tokensEmptyTitle,
                description: t.tokensEmptyDescription,
                action: { label: t.createToken, onSelect: onCreate },
              }
            : {
                variant: "no-data",
                title: t.tokensEmptyTitle,
                description: access.emptyNoSelf,
              }
        }
      />

      {revoking ? (
        <ConfirmDialog
          open
          onOpenChange={(open) => {
            if (!open) setRevoking(null);
          }}
          title={t.revokeTokenTitle}
          scope={<Chip>{t.createScope(revoking.tenant_name)}</Chip>}
          effect={
            <Trans
              id="account.revoke-token-effect"
              comment="Consequence line in the revoke token confirmation. The bold placeholder is the token's name. Revoke means to permanently stop it from working."
            >
              Revoking{" "}
              <ConfirmName className="font-semibold">{tokenName}</ConfirmName>{" "}
              permanently stops it from working. You can't undo this.
            </Trans>
          }
          clientImpact={t.revokeTokenClientImpact}
          confirmLabel={t.revokeTokenConfirm}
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
              t.tokenRevokeFailed(revoking.name, errorCopy(error).reason),
            )
          }
          onConfirm={async () => {
            await revoke.mutateAsync(revoking.id);
            toast.success(t.tokenRevoked(revoking.name));
          }}
        />
      ) : null}
    </Section>
  );
}
