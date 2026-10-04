import { useState, type ReactNode } from "react";
import { Trans } from "@lingui/react/macro";

import { Badge } from "@/components/badge";
import { Button } from "@/components/button";
import { Chip } from "@/components/chip-scoped-label";
import { ConfirmDialog, ConfirmName } from "@/components/confirm-dialog";
import {
  CreateEditDialog,
  CreateEditField,
  type CreateEditResult,
} from "@/components/create-edit-form";
import { FieldDescription, FieldLabel } from "@/components/field";
import { Icon } from "@/components/icon";
import { InlineAlert } from "@/components/inline-alert";
import { SecretRevealStep } from "@/components/secret-reveal";
import { Table, type TableColumn } from "@/components/table";
import { TextInput } from "@/components/text-input";
import { useToast } from "@/components/toast";

import { useApiErrorCopy } from "../../lib/api-error-copy";
import { useAuth } from "../../lib/auth";
import {
  useCreateMyToken,
  useMyTokens,
  useRevokeMyToken,
} from "../../lib/queries/account";
import { Timestamp } from "../../lib/timestamp";
import type { MyToken } from "../../lib/types-account";
import { useAccountMessages, useLifetimeMessages } from "./account.messages";
import { BOUNDED } from "./bounded";
import { expiryState } from "./expiry";
import { Section } from "./section";
import {
  daysToSend,
  lifetimeServerError,
  policyFromMe,
  validateLifetime,
} from "./token-lifetime";
import { TokenLifetimeField } from "./token-lifetime-field";

const TOKEN_PREFIX = "cg_";

/** Personal tokens: list, create (the secret is shown once, in the dialog's next step) and revoke. */
export function TokensSection({ zone }: { zone: string }) {
  const t = useAccountMessages();
  const lifetime = useLifetimeMessages();
  const errorCopy = useApiErrorCopy();
  const { me } = useAuth();
  const toast = useToast();
  const tokens = useMyTokens();
  const create = useCreateMyToken();
  const revoke = useRevokeMyToken();
  const [creating, setCreating] = useState(false);
  const [revoking, setRevoking] = useState<MyToken | null>(null);
  const [revokeError, setRevokeError] = useState<ReactNode>(null);

  const tokenName = revoking?.name ?? "";
  const openCreate = () => setCreating(true);
  const policy = policyFromMe(me);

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
      id: "role",
      header: t.colRole,
      priority: 3,
      minWidth: 90,
      cell: (r) => r.role,
    },
    {
      id: "created",
      header: t.colCreated,
      priority: 2,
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

  const onCreate = async (values: FormData): Promise<CreateEditResult> => {
    const name = String(values.get("name") ?? "").trim();
    try {
      const token = await create.mutateAsync({
        name,
        days: daysToSend(values),
      });
      return {
        ok: true,
        // The dialog itself toasts this message once; the page adds no second one.
        message: t.tokenCreated(token.name),
        // The reveal step brings its own header: one dialog, one title, one close.
        ownHeader: true,
        next: (api) => (
          <SecretRevealStep
            kind="token"
            title={t.revealTitle}
            secret={token.plaintext ?? ""}
            prefix={TOKEN_PREFIX}
            tenant={<Chip>{t.createScope(me.tenant.name)}</Chip>}
            meta={{
              name: token.name,
              // A personal token keeps the role it was created with.
              scope: token.role,
              // The server sets the expiry (the requested days, or its default) and returns it.
              expiry: token.expires_at ? (
                <Timestamp iso={token.expires_at} timeZone={zone} />
              ) : (
                t.noExpiry
              ),
            }}
            metaLabels={{
              name: t.summaryName,
              scope: t.revealRole,
              expiry: t.summaryExpires,
            }}
            hideClipboardReminder
            messages={{
              oneTimeNotice: () => t.revealNotice,
              doneUnavailableReason: () => t.revealDoneReason,
            }}
            snippets={[]}
            dismissGuard={api.dismissGuard}
            onCleared={() => undefined}
            onDone={api.close}
          />
        ),
      };
    } catch (error) {
      const fields = lifetimeServerError(error, lifetime);
      return {
        ok: false,
        error: {
          message: errorCopy(error).reason,
          ...(fields ? { fields } : {}),
        },
      };
    }
  };

  return (
    <Section
      id="tokens"
      title={t.sectionTokens}
      description={t.tokensDescription(me.organization.name)}
      action={{
        id: "create-token",
        label: t.createToken,
        leading: <Icon name="plus" size={16} />,
        onSelect: openCreate,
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
          action: { label: t.createToken, onSelect: openCreate },
        }}
      />

      <CreateEditDialog
        open={creating}
        onOpenChange={setCreating}
        title={t.createTitle}
        fieldCount={2}
        scope={t.createScope(me.tenant.name)}
        submitLabel={t.createSubmit}
        validate={(values) => ({
          ...(String(values.get("name") ?? "").trim() === ""
            ? { name: t.createNameRequired }
            : {}),
          ...validateLifetime(values, policy, lifetime),
        })}
        onSubmit={onCreate}
        size="lg"
      >
        <CreateEditField name="name" required>
          <FieldLabel>{t.createNameLabel}</FieldLabel>
          <TextInput name="name" autoComplete="off" inputMode="text" />
          <FieldDescription>{t.createNameDescription}</FieldDescription>
        </CreateEditField>
        <TokenLifetimeField policy={policy} />
      </CreateEditDialog>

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
              comment="Consequence line in the revoke token confirmation. The bold placeholder is the token’s name. Revoke means to permanently stop it from working."
            >
              Revoking{" "}
              <ConfirmName className="font-semibold">{tokenName}</ConfirmName>{" "}
              permanently stops it from working. You can’t undo this.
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
