import { useMemo } from "react";

import { Button } from "@/components/button";
import { InlineAlert } from "@/components/inline-alert";
import { Spinner } from "@/components/loading-indicator";
import { Tag, TagList } from "@/components/tag";

import { useApiErrorCopy } from "../../../lib/api-error-copy";
import { useSsoRules } from "../../../lib/queries/sso";
import type { SsoConnection, SsoMappingRule } from "../../../lib/types-sso";
import { useGrantLabel } from "./sso-hooks";
import { MAX_RULES, defaultMapping, groupRules } from "./sso-model";
import type { TenantOption } from "./sso-pickers";
import { useSsoMessages } from "./sso.messages";

export interface MappingEditorProps {
  orgId: string;
  connection: SsoConnection;
  canWrite: boolean;
  /** The organization's tenants; undefined when they cannot be listed (ids are then unnamed). */
  tenants: readonly TenantOption[] | undefined;
  onAdd: (prefill?: { attribute: string; value: string }) => void;
  onRemove: (rule: SsoMappingRule) => void;
  onChangeDefault: () => void;
}

/**
 * The rules of one connection, grouped by attribute and value: one row per value, with a chip for every tenant and role
 * it grants (one value, many pairs). The default access, used only when no rule matches, is stated above them, because
 * "no match" means "no access" unless one is set.
 */
export function MappingEditor({
  orgId,
  connection,
  canWrite,
  tenants,
  onAdd,
  onRemove,
  onChangeDefault,
}: MappingEditorProps) {
  const t = useSsoMessages();
  const describe = useApiErrorCopy();
  const rules = useSsoRules(orgId, connection.id, true);
  const { tenantName, grant } = useGrantLabel(tenants);
  const groups = useMemo(
    () => groupRules(rules.data ?? [], tenantName),
    // eslint-disable-next-line react-hooks/exhaustive-deps -- tenantName reads `tenants` through its map
    [rules.data, tenants],
  );
  const reason = canWrite ? {} : { unavailable: { reason: t.readOnlyReason } };
  const full = (rules.data?.length ?? 0) >= MAX_RULES;
  const addGate = full ? { unavailable: { reason: t.mapAtLimit } } : reason;
  const fallback = defaultMapping(connection);

  return (
    <section
      aria-labelledby="sso-mapping-heading"
      data-slot="sso-mapping-editor"
      className="grid min-w-0 gap-3"
    >
      <div className="grid gap-1">
        <h3
          id="sso-mapping-heading"
          className="m-0 text-body-strong text-fg-default"
        >
          {t.mapHeading}
        </h3>
        <p className="m-0 text-small text-fg-muted">{t.mapIntro}</p>
        <p className="m-0 text-small text-fg-muted">{t.mapSignIn}</p>
      </div>

      <div
        data-slot="sso-default-mapping"
        className="flex min-w-0 flex-wrap items-center justify-between gap-2 rounded-control border border-border-default px-3 py-2"
      >
        <p className="m-0 min-w-0 text-small">
          <strong>{t.mapDefaultLabel}.</strong>{" "}
          {fallback
            ? t.mapDefaultSome(grant(fallback.tenantId, fallback.role))
            : t.mapDefaultNone}
        </p>
        <Button
          type="button"
          variant="secondary"
          aria-haspopup="dialog"
          onClick={onChangeDefault}
          {...reason}
        >
          {t.mapChangeDefault}
        </Button>
      </div>

      {rules.isPending ? (
        <Spinner label={t.mapLoading} />
      ) : rules.isError ? (
        <InlineAlert tone="error" insertion="dynamic">
          <strong>{t.mapLoadFailed}</strong>{" "}
          <span>{describe(rules.error).reason}</span>{" "}
          <Button type="button" onClick={() => void rules.refetch()}>
            {t.retry}
          </Button>
        </InlineAlert>
      ) : groups.length === 0 ? (
        <p className="m-0 text-small text-fg-muted">{t.mapEmpty}</p>
      ) : (
        <ul
          aria-label={t.mapListLabel}
          className="m-0 grid list-none gap-2 p-0"
        >
          {groups.map((g) => (
            <li
              key={g.key}
              data-slot="sso-rule-group"
              className="grid min-w-0 gap-2 rounded-control border border-border-default p-3"
            >
              <div className="flex min-w-0 flex-wrap items-center justify-between gap-2">
                <span className="min-w-0 wrap-anywhere text-mono">
                  {t.mapValueLabel(g.attribute, g.value)}
                </span>
                <Button
                  type="button"
                  variant="secondary"
                  aria-haspopup="dialog"
                  onClick={() =>
                    onAdd({ attribute: g.attribute, value: g.value })
                  }
                  {...addGate}
                >
                  {t.mapAddTenant}
                </Button>
              </div>
              <TagList aria-label={t.mapValueLabel(g.attribute, g.value)}>
                {g.rules.map((rule) => (
                  <Tag
                    key={rule.id}
                    variant="input"
                    label={grant(rule.tenant_id, rule.role)}
                    onRemove={() => onRemove(rule)}
                    {...reason}
                  />
                ))}
              </TagList>
            </li>
          ))}
        </ul>
      )}

      <div className="flex min-w-0 flex-wrap items-center justify-between gap-2">
        <span className="text-small text-fg-muted">
          {t.mapRuleCount(rules.data?.length ?? 0)}
        </span>
        <Button
          type="button"
          aria-haspopup="dialog"
          onClick={() => onAdd()}
          {...addGate}
        >
          {t.mapAdd}
        </Button>
      </div>
    </section>
  );
}
