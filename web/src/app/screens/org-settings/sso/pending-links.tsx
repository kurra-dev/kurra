import { useState, type ReactNode } from "react";

import { Button } from "@/components/button";
import { Chip } from "@/components/chip-scoped-label";
import {
  CreateEditDialog,
  CreateEditField,
  type CreateEditResult,
  type FormErrors,
} from "@/components/create-edit-form";
import { FieldDescription, FieldLabel } from "@/components/field";
import { InlineAlert } from "@/components/inline-alert";
import { Spinner } from "@/components/loading-indicator";
import { TextInput } from "@/components/text-input";
import { useToast } from "@/components/toast";

import { useApiErrorCopy } from "../../../lib/api-error-copy";
import {
  useAddSsoPendingLink,
  useLinkUnclaimedAccounts,
  useRemoveSsoPendingLink,
  useSsoPendingLinks,
  useSsoUnclaimedAccounts,
} from "../../../lib/queries/sso";
import { Timestamp } from "../../../lib/timestamp";
import type { SsoConnection } from "../../../lib/types-sso";
import { serverFields } from "./sso-model";
import { useSsoLinksMessages } from "./sso-links.messages";
import { useSsoMessages } from "./sso.messages";

/**
 * The connection's pending account links, in its drawer: the existing accounts the next sign-in through it may
 * become, each with what may use it and when it expires. Owners link and revoke; auditors read.
 */
export function PendingLinks({
  orgId,
  connection,
  zone,
  canWrite,
  onLink,
}: {
  orgId: string;
  connection: SsoConnection;
  zone: string;
  canWrite: boolean;
  onLink: () => void;
}) {
  const t = useSsoLinksMessages();
  const describe = useApiErrorCopy();
  const toast = useToast();
  const links = useSsoPendingLinks(orgId, connection.id, true);
  const remove = useRemoveSsoPendingLink(orgId, connection.id);
  const unclaimed = useSsoUnclaimedAccounts(orgId, connection.id, true);
  const linkUnclaimed = useLinkUnclaimedAccounts(orgId, connection.id);
  const gate = canWrite ? {} : { unavailable: { reason: t.readOnlyReason } };
  // Accounts that have never signed in and have no live link here yet.
  const waiting = (unclaimed.data ?? []).filter(
    (u) => !(links.data ?? []).some((l) => l.user_id === u.id),
  );

  let body: ReactNode;
  if (links.isPending) body = <Spinner label={t.loading} />;
  else if (links.isError)
    body = (
      <InlineAlert tone="error" insertion="dynamic">
        <strong>{t.loadFailed}</strong>{" "}
        <span>{describe(links.error).reason}</span>{" "}
        <Button type="button" onClick={() => void links.refetch()}>
          {t.retry}
        </Button>
      </InlineAlert>
    );
  else if (links.data.length === 0)
    body = <p className="m-0 text-small text-fg-muted">{t.empty}</p>;
  else
    body = (
      <ul
        aria-labelledby="sso-links-heading"
        className="m-0 grid list-none gap-2 p-0"
      >
        {links.data.map((l) => (
          <li
            key={l.id}
            className="flex min-w-0 flex-wrap items-center justify-between gap-2"
            data-slot="sso-link"
          >
            <span className="grid min-w-0 gap-0.5">
              <span className="wrap-anywhere text-body-strong">
                {l.user_email}
              </span>
              <span className="text-small text-fg-muted">
                {l.external_subject ? (
                  <span className="text-mono wrap-anywhere">
                    {t.onlySubject(l.external_subject)}
                  </span>
                ) : (
                  t.anySubject
                )}
                {" · "}
                {t.expires} <Timestamp iso={l.expires_at} timeZone={zone} />
              </span>
            </span>
            <Button
              type="button"
              aria-label={t.revokeLabel(l.user_email)}
              loading={remove.isPending && remove.variables === l.id}
              onClick={() =>
                void remove
                  .mutateAsync(l.id)
                  .then(() => toast.success(t.revoked(l.user_email)))
                  .catch((failure: unknown) =>
                    toast.error(
                      `${t.revokeFailed} ${describe(failure).reason}`,
                    ),
                  )
              }
              {...gate}
            >
              {t.revokeAction}
            </Button>
          </li>
        ))}
      </ul>
    );

  return (
    <section
      aria-labelledby="sso-links-heading"
      data-slot="sso-links"
      className="grid min-w-0 gap-2"
    >
      <div className="flex min-w-0 flex-wrap items-center justify-between gap-2">
        <h3
          id="sso-links-heading"
          className="m-0 text-body-strong text-fg-default"
        >
          {t.heading}
        </h3>
        <Button type="button" aria-haspopup="dialog" onClick={onLink} {...gate}>
          {t.linkAction}
        </Button>
      </div>
      <p className="m-0 text-small text-fg-muted">{t.help}</p>
      {waiting.length > 0 ? (
        <InlineAlert tone="info" insertion="static" data-slot="sso-unclaimed">
          <span className="flex min-w-0 flex-wrap items-center justify-between gap-2">
            <span>{t.unclaimed(waiting.length)}</span>
            <Button
              type="button"
              loading={linkUnclaimed.isPending}
              onClick={() =>
                void linkUnclaimed
                  .mutateAsync()
                  .then((armed) =>
                    toast.success(t.linkedUnclaimed(armed.length)),
                  )
                  .catch((failure: unknown) =>
                    toast.error(
                      `${t.linkUnclaimedFailed} ${describe(failure).reason}`,
                    ),
                  )
              }
              {...gate}
            >
              {t.linkUnclaimedAction(waiting.length)}
            </Button>
          </span>
        </InlineAlert>
      ) : null}
      {body}
    </section>
  );
}

/** Link an existing account to the connection by its email, optionally only for one identity provider subject. */
export function LinkAccountDialog({
  orgId,
  orgName,
  connection,
  onClose,
}: {
  orgId: string;
  orgName: string;
  connection: SsoConnection;
  onClose: () => void;
}) {
  const t = useSsoLinksMessages();
  const { scope } = useSsoMessages();
  const errorCopy = useApiErrorCopy();
  const add = useAddSsoPendingLink(orgId, connection.id);
  const [email, setEmail] = useState("");
  const [subject, setSubject] = useState("");

  const onSubmit = async (): Promise<CreateEditResult> => {
    const trimmed = email.trim();
    try {
      await add.mutateAsync({
        email: trimmed,
        ...(subject.trim() ? { external_subject: subject.trim() } : {}),
      });
      return { ok: true, message: t.linked(trimmed) };
    } catch (error) {
      return {
        ok: false,
        error: {
          message: (
            <>
              {t.linkFailed} {errorCopy(error).reason}
            </>
          ),
          fields: serverFields(error),
        },
      };
    }
  };

  return (
    <CreateEditDialog
      open
      onOpenChange={(open) => {
        if (!open) onClose();
      }}
      title={t.dialogTitle(connection.name)}
      description={t.dialogDescription}
      scope={<Chip>{scope(orgName)}</Chip>}
      fieldCount={2}
      submitLabel={t.submit}
      validate={(): FormErrors =>
        email.trim() === "" ? { email: t.emailRequired } : {}
      }
      onSubmit={onSubmit}
    >
      <CreateEditField name="email" required>
        <FieldLabel>{t.emailLabel}</FieldLabel>
        <TextInput
          name="email"
          autoComplete="off"
          identifier
          inputMode="email"
          value={email}
          onValueChange={setEmail}
        />
        <FieldDescription>{t.emailHelp}</FieldDescription>
      </CreateEditField>
      <CreateEditField name="external_subject">
        <FieldLabel>{t.subjectLabel}</FieldLabel>
        <TextInput
          name="external_subject"
          autoComplete="off"
          identifier
          inputMode="text"
          value={subject}
          onValueChange={setSubject}
        />
        <FieldDescription>{t.subjectHelp}</FieldDescription>
      </CreateEditField>
    </CreateEditDialog>
  );
}
