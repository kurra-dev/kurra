import { useState } from "react";

import { Button } from "@/components/button";
import {
  Field,
  FieldDescription,
  FieldFormScope,
  FieldLabel,
} from "@/components/field";
import { InlineAlert } from "@/components/inline-alert";
import { Badge } from "@/components/badge";
import { Textarea } from "@/components/textarea";

import { useApiErrorCopy } from "../../../lib/api-error-copy";
import { usePreviewSsoMapping } from "../../../lib/queries/sso";
import type { SsoMappingPreview } from "../../../lib/types-sso";
import { useGrantLabel } from "./sso-hooks";
import { parseClaimLines } from "./sso-model";
import type { TenantOption } from "./sso-pickers";
import { useSsoMessages } from "./sso.messages";

/**
 * "What would this person get?": the person types what the provider would send, one name=value per line, and the server
 * evaluates it against the connection's rules without changing anything. The result lists the (tenant, role) pairs.
 */
export function Evaluator({
  orgId,
  connectionId,
  tenants,
}: {
  orgId: string;
  connectionId: string;
  tenants: readonly TenantOption[] | undefined;
}) {
  const t = useSsoMessages();
  const describe = useApiErrorCopy();
  const preview = usePreviewSsoMapping(orgId, connectionId);
  const { grant } = useGrantLabel(tenants);
  const [input, setInput] = useState("");
  const [problem, setProblem] = useState<string | null>(null);
  const [result, setResult] = useState<SsoMappingPreview | null>(null);
  const [error, setError] = useState<string | null>(null);
  // Arms the field's error (FLD-04): shown from the first check.
  const [submitted, setSubmitted] = useState(false);

  const run = async () => {
    setError(null);
    setSubmitted(true);
    const parsed = parseClaimLines(input);
    if (parsed.badLines.length > 0) {
      setProblem(t.evalBadLines(parsed.badLines.join(", ")));
      return;
    }
    setProblem(null);
    try {
      setResult(await preview.mutateAsync(parsed.attributes));
    } catch (failure) {
      setResult(null);
      setError(`${t.evalFailed} ${describe(failure).reason}`);
    }
  };

  return (
    <section
      aria-labelledby="sso-eval-heading"
      data-slot="sso-evaluator"
      className="grid min-w-0 gap-3"
    >
      <div className="grid gap-1">
        <h3
          id="sso-eval-heading"
          className="m-0 text-body-strong text-fg-default"
        >
          {t.evalHeading}
        </h3>
        <p className="m-0 text-small text-fg-muted">{t.evalHelp}</p>
      </div>
      <FieldFormScope submitted={submitted} busy={preview.isPending}>
        <Field {...(problem ? { error: problem } : {})}>
          <FieldLabel>{t.evalLabel}</FieldLabel>
          <Textarea
            name="claims"
            spellCheck={false}
            placeholder={t.evalPlaceholder}
            value={input}
            onValueChange={(next) => {
              setInput(next);
              setProblem(null);
            }}
          />
          <FieldDescription>{t.evalSeats}</FieldDescription>
        </Field>
      </FieldFormScope>
      <div>
        <Button
          type="button"
          loading={preview.isPending}
          onClick={() => void run()}
        >
          {t.evalSubmit}
        </Button>
      </div>
      {error ? (
        <InlineAlert tone="error" insertion="dynamic">
          {error}
        </InlineAlert>
      ) : null}
      {result ? (
        <div
          role="group"
          aria-label={t.evalResultLabel}
          data-slot="sso-eval-result"
          className="grid min-w-0 gap-2"
        >
          {result.access ? (
            <>
              <p className="m-0 text-small-strong">
                {t.evalHasAccess(result.grants.length)}
              </p>
              {result.used_default ? (
                <p className="m-0 text-small text-fg-muted">
                  {t.evalUsedDefault}
                </p>
              ) : null}
              <ul className="m-0 grid list-none gap-1 p-0">
                {result.grants.map((g) => (
                  <li
                    key={g.tenant_id}
                    className="flex min-w-0 flex-wrap items-center gap-2"
                  >
                    <span className="wrap-anywhere">
                      {grant(g.tenant_id, g.role)}
                    </span>
                    <Badge>
                      {g.source === "default"
                        ? t.evalFromDefault
                        : t.evalFromRule}
                    </Badge>
                  </li>
                ))}
              </ul>
            </>
          ) : (
            <InlineAlert tone="warning" insertion="dynamic">
              {t.evalNoAccess}
            </InlineAlert>
          )}
          {result.skipped.map((s) => (
            <InlineAlert
              key={s.tenant_id + s.role}
              tone="warning"
              insertion="dynamic"
            >
              {t.evalSkipped(
                grant(s.tenant_id, s.role),
                s.reason === "tenant_unavailable"
                  ? t.evalSkipTenant
                  : t.evalSkipRole,
              )}
            </InlineAlert>
          ))}
        </div>
      ) : null}
    </section>
  );
}
