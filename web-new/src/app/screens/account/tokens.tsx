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
import { useAuth } from "../../lib/auth";
import { useMyTokens, useRevokeMyToken } from "../../lib/queries/account";
import { Timestamp } from "../../lib/timestamp";
import type { MyToken } from "../../lib/types-account";
import { useAccountMessages } from "./account.messages";
import { BOUNDED } from "./bounded";
import { expiryState } from "./expiry";
import { Section } from "./section";
import { useTokenMessages } from "./tokens.messages";

/** Personal tokens: list and revoke. Creating one is its own page (`onCreate` opens it). */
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
  const { me } = useAuth();
  const toast = useToast();
  const tokens = useMyTokens();
  const revoke = useRevokeMyToken();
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
      cell: (r) => r.name,
    },
    {
      id: "tenant",
      header: t.colTenant,
      priority: 2,
      minWidth: 120,
      cell: (r) => r.tenant_name,
    },
    {
      id: "permissions",
      header: access.colPermissions,
      priority: 2,
      minWidth: 110,
      cell: (r) => access.permissionCount(r.scope.permissions.length),
    },
    {
      id: "registries",
      header: access.colRegistries,
      priority: 2,
      minWidth: 120,
      cell: (r) =>
        r.scope.registry_scope === "selected"
          ? access.registryCount(r.scope.registry_ids.length)
          : access.allRegistries,
    },
    {
      id: "created",
      header: t.colCreated,
      priority: 3,
      width: 200,
      cell: (r) => <Timestamp iso={r.created_at} timeZone={zone} />,
    },
    {
      id: "last-used",
      header: t.colLastUsed,
      priority: 2,
      width: 200,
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
      width: 240,
      cell: (r) => {
        if (!r.expires_at) return t.noExpiry;
        const state = expiryState(r.expires_at, Date.now());
        return (
          <span className="inline-flex min-w-0 items-center gap-2">
            <Timestamp iso={r.expires_at} timeZone={zone} />
            {state ? (
              <Badge>{state === "expired" ? t.expired : t.expiresSoon}</Badge>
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
      width: 20,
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
      description={t.tokensDescription(me.organization.name)}
      action={{
        id: "create-token",
        label: t.createToken,
        leading: <Icon name="plus" size={16} />,
        onSelect: onCreate,
      }}
    >
      <Table
        variant="registry"
        aria-label={t.tokensTableLabel}
        columns={columns}
        rows={tokens.data ?? []}
        getRowLabel={(r) => r.name}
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
        empty={{
          variant: "no-data",
          title: t.tokensEmptyTitle,
          description: t.tokensEmptyDescription,
          action: { label: t.createToken, onSelect: onCreate },
        }}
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
