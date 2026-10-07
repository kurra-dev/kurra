import { useState } from "react";

import { Button } from "@/components/button";
import { InlineAlert } from "@/components/inline-alert";
import { Radio, RadioGroup, RadioGroupLabel } from "@/components/radio";
import { useAnnounce } from "@/hooks";

import { APIError } from "../../lib/api";
import { useApiErrorCopy } from "../../lib/api-error-copy";
import { useVerifyUpstreamCredential } from "../../lib/queries/registries";
import { Timestamp } from "../../lib/timestamp";
import type {
  UpstreamCredential,
  VerifyCredentialResult,
} from "../../lib/types-registries";
import {
  useCredentialsMessages,
  type CredentialsMessages,
} from "./credentials.messages";

/** An active mirror a check can run against. */
export interface VerifyCandidate {
  id: string;
  label: string;
}

export interface VerifyPanelProps {
  tenantId: string;
  credential: UpstreamCredential;
  candidates: readonly VerifyCandidate[];
  /** This person can list mirrors (registries:read); when not, only the ones known to use the credential are offered. */
  canListMirrors: boolean;
  canWrite: boolean;
  /** The zone the "Checked" time is drawn in. */
  zone: string;
}

type Outcome =
  | { kind: "result"; result: VerifyCredentialResult; mirror: string }
  | { kind: "error"; message: string };

/** Our wording for a failed call: the server's own sentence is only shown for a completed check. */
function errorMessage(
  error: unknown,
  t: CredentialsMessages,
  fallback: (error: unknown) => string,
): string {
  if (error instanceof APIError) {
    if (error.status === 429) return t.verifyTooSoon;
    if (error.status === 404) return t.verifyGone;
    if (error.status === 422) return t.verifyNotMirror;
  }
  return fallback(error);
}

/**
 * "Verify": one probe of a mirror's upstream with the credential applied, result inline and announced politely. It never
 * touches the secret: the server holds it, sends nothing back about it and its answer is a fixed sentence. The result is
 * local state, dropped when the credential changes (the drawer keys this panel by credential id).
 */
export function VerifyPanel({
  tenantId,
  credential,
  candidates,
  canListMirrors,
  canWrite,
  zone,
}: VerifyPanelProps) {
  const t = useCredentialsMessages();
  const errorCopy = useApiErrorCopy();
  const announce = useAnnounce();
  const verify = useVerifyUpstreamCredential(tenantId);
  const [picked, setPicked] = useState<string | null>(null);
  const [outcome, setOutcome] = useState<Outcome | null>(null);

  const chosen = candidates.find((c) => c.id === picked) ?? candidates[0];
  const reason = !canWrite
    ? t.needsWrite
    : !chosen
      ? canListMirrors
        ? t.verifyNoMirror
        : t.verifyNoMirrorList
      : null;

  // The credential's display name (never its secret, which this page never holds).
  const subject = credential.name;
  const run = () => {
    if (!chosen) return;
    setOutcome(null);
    verify.mutate(
      { id: credential.id, registryId: chosen.id },
      {
        onSuccess: (result) => {
          setOutcome({ kind: "result", result, mirror: chosen.label });
          announce(
            result.ok
              ? t.verifyAnnounceOk(subject)
              : t.verifyAnnounceFail(subject, result.message),
            { politeness: "polite", key: "credentials:verify" },
          );
        },
        onError: (error) => {
          const message = errorMessage(error, t, (e) => errorCopy(e).reason);
          setOutcome({ kind: "error", message });
          announce(t.verifyAnnounceFail(subject, message), {
            politeness: "polite",
            key: "credentials:verify",
          });
        },
      },
    );
  };

  return (
    <div data-slot="credential-verify" className="grid gap-3">
      <p className="m-0 text-small text-fg-muted">{t.verifyHelp}</p>
      {candidates.length > 1 ? (
        <RadioGroup
          value={chosen?.id ?? ""}
          onValueChange={(v) => {
            if (v) {
              setPicked(v);
              setOutcome(null);
            }
          }}
        >
          <RadioGroupLabel>{t.verifyMirrorLabel}</RadioGroupLabel>
          {candidates.map((c) => (
            <Radio key={c.id} value={c.id}>
              {c.label}
            </Radio>
          ))}
        </RadioGroup>
      ) : chosen ? (
        <p className="m-0 text-small">{t.verifyOne(chosen.label)}</p>
      ) : null}
      <div>
        <Button
          loading={verify.isPending}
          onClick={run}
          {...(reason ? { unavailable: { reason } } : {})}
        >
          {verify.isPending ? t.verifying : t.verifyAction}
        </Button>
      </div>
      {outcome?.kind === "result" ? (
        <VerifyResult
          result={outcome.result}
          mirror={outcome.mirror}
          zone={zone}
          t={t}
        />
      ) : outcome?.kind === "error" ? (
        <InlineAlert tone="error" title={t.verifyFailedTitle}>
          {outcome.message}
        </InlineAlert>
      ) : null}
    </div>
  );
}

function VerifyResult({
  result,
  mirror,
  zone,
  t,
}: {
  result: VerifyCredentialResult;
  mirror: string;
  zone: string;
  t: CredentialsMessages;
}) {
  const tone = result.ok ? "success" : result.reachable ? "warning" : "error";
  const title = result.ok
    ? t.verifyOkTitle
    : result.reachable
      ? t.verifyRejectedTitle
      : t.verifyUnreachableTitle;
  return (
    <InlineAlert tone={tone} title={title}>
      <span className="grid gap-1">
        <span>{result.message}</span>
        <span className="text-small text-fg-muted">
          {mirror}
          {result.status ? ` · ${t.verifyStatus(result.status)}` : ""}
          {" · "}
          {t.verifyChecked}{" "}
          <Timestamp iso={result.checked_at} timeZone={zone} />
        </span>
      </span>
    </InlineAlert>
  );
}
