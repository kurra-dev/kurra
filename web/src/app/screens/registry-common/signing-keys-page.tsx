import { useState, type ReactNode } from "react";

import { Button } from "@/components/button";
import { Chip } from "@/components/chip-scoped-label";
import { Icon } from "@/components/icon";
import { IconButton } from "@/components/icon-button";
import { InlineAlert } from "@/components/inline-alert";
import { Table, type TableColumn } from "@/components/table";
import { EMPTY_VALUE } from "@/hooks";

import { useApiErrorCopy } from "../../lib/api-error-copy";
import { useSigningKeys } from "../../lib/queries/signing-keys";
import { Timestamp } from "../../lib/timestamp";
import type {
  Registry,
  SigningKey,
  SigningKeyType,
} from "../../lib/types-registries";
import { signingKeyName, sortSigningKeys } from "./signing-keys-model";
import { RevokeKeyDialog } from "./signing-keys-revoke";
import {
  useSigningKeysMessages,
  type SigningKeysMessages,
} from "./signing-keys.messages";

const isExpired = (k: SigningKey) =>
  k.revoked_at === null &&
  k.expires_at_key !== null &&
  new Date(k.expires_at_key).getTime() < Date.now();

function columns(
  t: SigningKeysMessages,
  focusKey: string | undefined,
  onRevoke: (k: SigningKey) => void,
): readonly TableColumn<SigningKey>[] {
  return [
    {
      id: "label",
      header: t.colLabel,
      identity: true,
      priority: 1,
      minWidth: 140,
      sortable: true,
      sortValue: (k) => signingKeyName(k),
      cell: (k) => (
        <span className="flex min-w-0 flex-wrap items-center gap-2">
          <span className="min-w-0 truncate">{signingKeyName(k)}</span>
          {k.id === focusKey ? <Chip>{t.linked}</Chip> : null}
        </span>
      ),
    },
    {
      id: "status",
      header: t.colStatus,
      priority: 1,
      width: 112,
      sortable: true,
      sortValue: (k) => (k.revoked_at ? 2 : isExpired(k) ? 1 : 0),
      cell: (k) =>
        k.revoked_at ? (
          <Chip>{t.revoked}</Chip>
        ) : isExpired(k) ? (
          <Chip>{t.expired}</Chip>
        ) : (
          <Chip>{t.active}</Chip>
        ),
    },
    {
      id: "kind",
      header: t.colKind,
      priority: 3,
      hiddenByDefault: true,
      width: 168,
      sortable: true,
      sortValue: (k) => t.typeName(k.key_type as SigningKeyType),
      cell: (k) => t.typeName(k.key_type as SigningKeyType),
    },
    {
      id: "key-id",
      header: t.factKeyId,
      priority: 2,
      width: 176,
      mono: true,
      sortable: true,
      sortValue: (k) => k.key_id,
      cell: (k) => k.key_id,
    },
    {
      id: "fingerprint",
      header: t.factFingerprint,
      priority: 3,
      width: 232,
      mono: true,
      truncate: "middle",
      sortable: true,
      sortValue: (k) => k.fingerprint,
      cell: (k) => k.fingerprint,
    },
    {
      id: "algorithm",
      header: t.factAlgorithm,
      priority: 3,
      width: 104,
      sortable: true,
      sortValue: (k) => k.algorithm,
      cell: (k) => t.algorithm(k.algorithm, k.bits),
    },
    {
      id: "added",
      header: t.factAdded,
      priority: 3,
      width: 128,
      sortable: true,
      sortValue: (k) => k.added_at,
      cell: (k) => <Timestamp iso={k.added_at} format="date" />,
    },
    {
      id: "expires",
      header: t.factExpires,
      priority: 3,
      hiddenByDefault: true,
      width: 128,
      sortable: true,
      sortValue: (k) => k.expires_at_key,
      cell: (k) =>
        k.expires_at_key ? (
          <Timestamp iso={k.expires_at_key} format="date" />
        ) : (
          <span className="text-fg-muted">{t.noExpiry}</span>
        ),
    },
    {
      id: "revoke",
      header: t.colActions,
      kind: "actions",
      priority: 1,
      cell: (k) =>
        k.revoked_at ? (
          <span aria-hidden="true">{EMPTY_VALUE}</span>
        ) : (
          <IconButton
            aria-label={t.revoke(signingKeyName(k))}
            onClick={() => onRevoke(k)}
          >
            <Icon name="delete" size={16} />
          </IconButton>
        ),
    },
  ];
}

/**
 * One registry's signing keys: a count above a table of every key, and a typed confirmation to revoke one
 * (registries:admin). It is the body of the signing keys section of a registry's Edit page, which also has the button that
 * registers a key. `focusKey` marks the key a verified file's Trust row linked to.
 */
export function SigningKeysPanel({
  registry,
  tenantId,
  tenantName,
  canAdmin,
  focusKey,
}: {
  registry: Registry;
  tenantId: string;
  tenantName: string;
  canAdmin: boolean;
  focusKey?: string | undefined;
}) {
  const t = useSigningKeysMessages();
  const apiError = useApiErrorCopy();
  const list = useSigningKeys(tenantId, registry.id, canAdmin);
  const [revoking, setRevoking] = useState<SigningKey | null>(null);
  const hosted = registry.kind === "hosted";
  const keys = sortSigningKeys(list.data?.data ?? []);

  const revokedCount = keys.filter((k) => k.revoked_at !== null).length;

  let body: ReactNode;
  if (!canAdmin) body = <InlineAlert tone="info">{t.needsAdmin}</InlineAlert>;
  else
    body = (
      <div className="grid min-w-0 gap-3">
        {list.isError ? (
          <InlineAlert tone="error" insertion="dynamic">
            <span>{t.loadError(apiError(list.error).reason)}</span>{" "}
            <Button onClick={() => void list.refetch()}>{t.retry}</Button>
          </InlineAlert>
        ) : (
          <>
            {list.isSuccess && keys.length > 0 ? (
              <p className="m-0 text-small text-fg-muted">
                {t.summary(keys.length - revokedCount, revokedCount)}
              </p>
            ) : null}
            <Table<SigningKey>
              variant="ledger"
              aria-label={t.listLabel}
              columns={columns(t, focusKey, setRevoking)}
              rows={keys}
              clientSort
              getRowLabel={(k) => signingKeyName(k)}
              status={list.isPending ? "loading" : "ready"}
              refreshing={list.isFetching && !list.isPending}
              scroll="self"
              className="isolate max-h-[32rem]"
              empty={{
                variant: "no-data",
                title: t.emptyTitle,
                description: hosted ? t.emptyHosted : t.emptyMirror,
              }}
            />
          </>
        )}
      </div>
    );

  return (
    <>
      {body}
      {revoking ? (
        <RevokeKeyDialog
          registry={registry}
          signingKey={revoking}
          tenantId={tenantId}
          tenantName={tenantName}
          onClose={() => setRevoking(null)}
        />
      ) : null}
    </>
  );
}
