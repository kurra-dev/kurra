import { useState } from "react";

import { Button } from "@/components/button";
import { Field, FieldLabel } from "@/components/field";
import { InlineAlert } from "@/components/inline-alert";
import { TextInput } from "@/components/text-input";
import { useAnnounce } from "@/hooks";

import { useApiErrorCopy } from "../../lib/api-error-copy";
import { useTestTrustPolicy } from "../../lib/queries/workload-identity";
import type {
  TestPolicyResponse,
  TrustPolicy,
  WorkloadProvider,
} from "../../lib/types-workload-identity";
import {
  sampleFrom,
  testVerdict,
  type TestVerdict,
} from "./workload-identity-model";
import {
  useWorkloadIdentityMessages,
  type WorkloadIdentityMessages,
} from "./workload-identity.messages";

export interface TestPanelProps {
  /** The tenant's own policies are shown; another tenant's that would win is only said to exist. */
  tenantId: string;
  policy: TrustPolicy;
  /** The provider's own words for the three fields; undefined when this server no longer lists it. */
  provider: WorkloadProvider | undefined;
}

/** The sentence a verdict reads as. */
function verdictText(v: TestVerdict, t: WorkloadIdentityMessages): string {
  switch (v.kind) {
    case "used":
      return t.verdictUsed;
    case "shadowed":
      return v.otherTenant ? t.verdictOtherTenant : t.verdictShadowed;
    case "no-match": {
      if (v.condition === "service_principal_deleted")
        return t.verdictDeadPrincipal;
      const field = t.condition(v.condition);
      return v.actual === ""
        ? t.verdictNoMatchEmpty(field, v.pattern)
        : t.verdictNoMatch(field, v.pattern, v.actual);
    }
  }
}

/**
 * "Test this policy": a sample job (repository, ref, environment) is run through the same matching an exchange uses. It
 * says whether this policy would be used, and why not when it would not. Nothing is issued and nothing is audited.
 */
export function TestPanel({ tenantId, policy, provider }: TestPanelProps) {
  const t = useWorkloadIdentityMessages();
  const errorCopy = useApiErrorCopy();
  const announce = useAnnounce();
  const test = useTestTrustPolicy(tenantId);
  const start = sampleFrom(policy);
  const [repository, setRepository] = useState(start.repository);
  const [ref, setRef] = useState(start.ref);
  const [environment, setEnvironment] = useState(start.environment);
  const [outcome, setOutcome] = useState<
    | { kind: "result"; response: TestPolicyResponse; verdict: TestVerdict }
    | { kind: "error"; message: string }
    | null
  >(null);

  const run = () => {
    setOutcome(null);
    test.mutate(
      {
        provider: policy.provider,
        repository: repository.trim(),
        ref: ref.trim(),
        environment: environment.trim(),
        policy_id: policy.id,
      },
      {
        onSuccess: (response) => {
          const result = response.results.find(
            (r) => r.policy_id === policy.id,
          );
          if (!result) {
            setOutcome({
              kind: "error",
              message: t.testFailed(t.gone),
            });
            return;
          }
          const verdict = testVerdict(
            result,
            response.winner,
            response.winner_in_other_tenant,
          );
          setOutcome({ kind: "result", response, verdict });
          announce(verdictText(verdict, t), {
            politeness: "polite",
            key: "workload-identity:test",
          });
        },
        onError: (error) =>
          setOutcome({
            kind: "error",
            message: t.testFailed(errorCopy(error).reason),
          }),
      },
    );
  };

  const winner = outcome?.kind === "result" ? outcome.response.winner : null;
  return (
    <div data-slot="workload-identity-test" className="grid gap-3">
      <p className="m-0 text-small text-fg-muted">{t.testIntro}</p>
      <div role="group" aria-label={t.testSampleLabel} className="grid gap-3">
        <Field>
          <FieldLabel>
            {provider?.repository.label ?? t.condition("repository")}
          </FieldLabel>
          <TextInput
            name="test-repository"
            autoComplete="off"
            inputMode="text"
            value={repository}
            onValueChange={setRepository}
          />
        </Field>
        <Field optional>
          <FieldLabel>{provider?.ref.label ?? t.condition("ref")}</FieldLabel>
          <TextInput
            name="test-ref"
            autoComplete="off"
            inputMode="text"
            value={ref}
            onValueChange={setRef}
          />
        </Field>
        {provider === undefined || provider.environment ? (
          <Field optional>
            <FieldLabel>
              {provider?.environment?.label ?? t.condition("environment")}
            </FieldLabel>
            <TextInput
              name="test-environment"
              autoComplete="off"
              inputMode="text"
              value={environment}
              onValueChange={setEnvironment}
            />
          </Field>
        ) : null}
      </div>
      <div>
        <Button loading={test.isPending} onClick={run}>
          {t.testRun}
        </Button>
      </div>
      {outcome?.kind === "result" ? (
        <InlineAlert
          tone={
            outcome.verdict.kind === "used"
              ? "success"
              : outcome.verdict.kind === "shadowed"
                ? "warning"
                : "info"
          }
          insertion="dynamic"
        >
          <span className="grid gap-1">
            <span>{verdictText(outcome.verdict, t)}</span>
            {outcome.verdict.kind !== "used" && winner ? (
              <span className="text-small">
                {t.verdictOther}:{" "}
                <span className="text-mono">{winner.repository}</span>
                {winner.ref ? ` @ ${winner.ref}` : ""} (
                {winner.service_principal_name})
              </span>
            ) : null}
            {outcome.verdict.kind !== "used" && !outcome.response.matched ? (
              <span className="text-small">{t.verdictNone}</span>
            ) : null}
            {outcome.verdict.kind === "no-match" &&
            outcome.response.winner_in_other_tenant ? (
              <span className="text-small">{t.verdictOtherTenantWins}</span>
            ) : null}
          </span>
        </InlineAlert>
      ) : outcome?.kind === "error" ? (
        <InlineAlert tone="error" insertion="dynamic">
          {outcome.message}
        </InlineAlert>
      ) : null}
    </div>
  );
}
