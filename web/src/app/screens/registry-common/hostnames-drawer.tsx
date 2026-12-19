import { useState, type ReactNode } from "react";
import { Trans } from "@lingui/react/macro";

import { Badge } from "@/components/badge";
import { Button } from "@/components/button";
import { Chip } from "@/components/chip-scoped-label";
import { CodeBlock } from "@/components/code-block";
import { ConfirmDialog, ConfirmName } from "@/components/confirm-dialog";
import {
  Drawer,
  DrawerBody,
  DrawerClose,
  DrawerContent,
  DrawerDescription,
  DrawerFooter,
  DrawerHeader,
  DrawerTitle,
} from "@/components/drawer";
import { Field, FieldDescription, FieldLabel } from "@/components/field";
import { InlineAlert } from "@/components/inline-alert";
import { TextInput } from "@/components/text-input";
import { useToast } from "@/components/toast";

import { APIError } from "../../lib/api";
import { useApiErrorCopy } from "../../lib/api-error-copy";
import { useAuth } from "../../lib/auth";
import {
  useDiscovery,
  useHostnameChallenge,
  useReleaseRegistryHostname,
  useUpdateRegistry,
} from "../../lib/queries/registries";
import { useEntitlements } from "../../lib/queries/shell";
import { formatInstant } from "../../lib/time";
import type { Registry } from "../../lib/types-registries";
import {
  canRelease,
  customHostCount,
  dnsLines,
  hasRoomForHost,
  hostStatus,
  hostsOf,
  isUnderBaseDomain,
  needsDnsRecord,
  normalizeHostname,
  platformHostname,
  serverSentence,
  validateHostname,
  type RegistryHostname,
} from "./hostnames-model";
import { useHostnamesMessages } from "./hostnames.messages";
import { useRegistryCommonMessages } from "./registry-common.messages";

/**
 * Why a hostname change or release failed, in words: the server's own sentence when it names the hostname (it says which DNS
 * record to add, or who holds the name), else the generic reason for the status.
 */
function failureReason(
  error: unknown,
  reasonOf: (error: unknown) => string,
): string {
  if (error instanceof APIError) {
    const named = error.details?.find((d) =>
      ["hostname", "confirm_hostname_change", "confirm"].includes(d.field),
    );
    if (named) return serverSentence(named.message);
  }
  return reasonOf(error);
}

export interface HostnamesDrawerProps {
  registry: Registry;
  tenantId: string;
  tenantName: string;
  open: boolean;
  onOpenChange: (open: boolean) => void;
}

/**
 * The hostnames of a Docker, Terraform or OCI Helm registry: every host it is reached on, which one Kurra tells clients to
 * use, and the two things that can be done to them. Using another hostname changes the address Kurra advertises, so it asks
 * for the new hostname to be typed (the API asks for the same echo); the old one keeps serving. Releasing one is what stops
 * it serving, so it is typed too, and says who may take the name afterwards. A drawer rather than a dialog, because the
 * overlay rules let a drawer open a confirmation and a dialog not (OVS-04).
 */
export function HostnamesDrawer({
  registry,
  tenantId,
  tenantName,
  open,
  onOpenChange,
}: HostnamesDrawerProps) {
  const t = useHostnamesMessages();
  const common = useRegistryCommonMessages();
  const describe = useApiErrorCopy();
  const toast = useToast();
  const { me } = useAuth();
  const discovery = useDiscovery();
  const limit = useEntitlements(me.organization.id).data
    ?.max_registry_hostnames;
  const update = useUpdateRegistry(tenantId);
  const release = useReleaseRegistryHostname(tenantId);

  const [draft, setDraft] = useState("");
  const [changing, setChanging] = useState<string | null>(null);
  const [releasing, setReleasing] = useState<string | null>(null);
  const [error, setError] = useState<ReactNode>(null);

  const hosts = hostsOf(registry);
  const primary = hosts.find((h) => h.primary)?.hostname ?? "";
  const used = customHostCount(hosts);
  const room = hasRoomForHost(used, limit);
  const baseDomain = discovery.data?.registry_base_domain ?? "";
  const verify = discovery.data?.registry_hostname_verify ?? "cname";
  const name = registry.display_name;
  const platform =
    hosts.find((h) => h.kind === "platform")?.hostname ??
    platformHostname(registry.slug, baseDomain);

  const typed = normalizeHostname(draft);
  const problem = typed ? validateHostname(typed, baseDomain) : null;
  const held = hosts.some((h) => h.hostname === typed);
  const addable =
    typed !== "" && problem === null && typed !== primary && (held || room);
  const showDns =
    typed !== "" &&
    problem === null &&
    !held &&
    needsDnsRecord(typed, baseDomain, verify);
  const challenge = useHostnameChallenge(tenantId, showDns);

  const close = (next: boolean) => {
    if (!next) {
      setDraft("");
      setError(null);
    }
    onOpenChange(next);
  };

  const statusOf = (h: RegistryHostname): ReactNode => {
    const status = hostStatus(h);
    if (status === "failing")
      return (
        <>
          <span>
            {t.failing(
              formatInstant(h.verify_failing_since!, { format: "date" }),
            )}
          </span>
          <span className="text-fg-muted">{t.failingHelp}</span>
        </>
      );
    return status === "verified" ? <span>{t.verified}</span> : null;
  };

  return (
    <>
      <Drawer variant="inspector" open={open} onOpenChange={close}>
        <DrawerContent data-slot="hostnames-drawer" dismissOnOutsidePress>
          <DrawerHeader scope={<Chip>{common.scope(tenantName)}</Chip>}>
            <DrawerTitle>{t.drawerTitle(name)}</DrawerTitle>
            <DrawerDescription>{t.drawerDescription}</DrawerDescription>
          </DrawerHeader>
          <DrawerBody>
            <ul
              aria-label={t.listLabel}
              className="m-0 flex list-none flex-col gap-3 p-0"
            >
              {hosts.map((h) => (
                <li
                  key={h.hostname}
                  className="flex flex-col gap-1 border-b border-border-default pb-3 last:border-b-0 last:pb-0"
                >
                  <div className="flex flex-wrap items-center gap-2">
                    <span className="font-mono wrap-anywhere">
                      {h.hostname}
                    </span>
                    {h.primary ? <Badge>{t.primary}</Badge> : null}
                    <Badge variant="outline">
                      {h.kind === "platform" ? t.platform : t.custom}
                    </Badge>
                  </div>
                  <div className="flex flex-col gap-1 text-small">
                    {statusOf(h)}
                  </div>
                  <div className="flex flex-wrap gap-2">
                    {!h.primary ? (
                      <Button
                        type="button"
                        onClick={() => {
                          setError(null);
                          setChanging(h.hostname);
                        }}
                      >
                        {t.makePrimary}
                      </Button>
                    ) : null}
                    {canRelease(h) ? (
                      <Button
                        type="button"
                        variant="danger"
                        onClick={() => {
                          setError(null);
                          setReleasing(h.hostname);
                        }}
                      >
                        {t.release}
                      </Button>
                    ) : null}
                  </div>
                </li>
              ))}
            </ul>

            {limit ? (
              <p className="m-0 text-small text-fg-muted">
                {t.usage(used, limit)}. {t.usageHelp}
              </p>
            ) : null}

            <section className="flex flex-col gap-3">
              <h3 className="m-0 text-body-strong">{t.addTitle}</h3>
              {!room && !held ? (
                <InlineAlert tone="info">
                  {t.limitReached(limit ?? 0)}
                </InlineAlert>
              ) : null}
              <Field
                error={problem ? t.problem(problem, baseDomain) : undefined}
              >
                <FieldLabel>{t.addLabel}</FieldLabel>
                <TextInput
                  value={draft}
                  onValueChange={setDraft}
                  placeholder={t.customPlaceholder}
                  autoComplete="off"
                  inputMode="text"
                  identifier
                  disabled={!room && !held}
                />
                <FieldDescription>{t.addHelp}</FieldDescription>
              </Field>
              {showDns ? (
                <div className="flex flex-col gap-2">
                  <h4 className="m-0 text-body-strong">{t.dnsTitle}</h4>
                  <CodeBlock
                    code={dnsLines(typed, platform, challenge.data)}
                    label={t.dnsRecordLabel}
                    lineNumbers="off"
                    defaultWrap
                  />
                  <p className="m-0 text-small text-fg-muted">{t.dnsExplain}</p>
                </div>
              ) : null}
              <div>
                <Button
                  type="button"
                  variant="primary"
                  disabled={!addable}
                  onClick={() => {
                    setError(null);
                    setChanging(typed);
                  }}
                >
                  {t.addSubmit}
                </Button>
              </div>
            </section>
          </DrawerBody>
          <DrawerFooter>
            <DrawerClose asChild>
              <Button>{t.close}</Button>
            </DrawerClose>
          </DrawerFooter>
        </DrawerContent>
      </Drawer>

      {changing ? (
        <ConfirmDialog
          open
          onOpenChange={(next) => {
            if (!next) setChanging(null);
          }}
          title={t.changeTitle(changing)}
          scope={<Chip>{common.scope(tenantName)}</Chip>}
          effect={
            <Trans
              id="registry-common.hostnames.change-effect"
              comment="Effect line in the dialog that makes a hostname the registry's primary one. The bold part is the hostname, which the person types to confirm."
            >
              This makes{" "}
              <ConfirmName className="font-semibold">{changing}</ConfirmName>{" "}
              the hostname Kurra tells clients to use.
            </Trans>
          }
          consequences={[
            t.changeConsequenceOld(primary),
            t.changeConsequenceRecords,
            t.changeConsequenceLogin,
          ]}
          clientImpact={t.changeClientImpact(changing)}
          confirmLabel={t.changeConfirm}
          target={{ kind: "single", name: changing }}
          typed="always"
          showMatchStatus={false}
          impact={{
            tenantCount: 1,
            cachedItemCount: 0,
            credentialLastUsedAt: null,
          }}
          error={
            error ? (
              <InlineAlert tone="error" insertion="dynamic">
                {error}
              </InlineAlert>
            ) : null
          }
          onError={(e) =>
            setError(
              t.changeFailed(
                changing,
                failureReason(e, (x) => describe(x).reason),
              ),
            )
          }
          onConfirm={async () => {
            await update.mutateAsync({
              id: registry.id,
              input: { hostname: changing, confirm_hostname_change: changing },
            });
            toast.success(t.changed(changing));
            setChanging(null);
            setDraft("");
          }}
        />
      ) : null}

      {releasing ? (
        <ConfirmDialog
          open
          onOpenChange={(next) => {
            if (!next) setReleasing(null);
          }}
          title={t.releaseTitle(releasing)}
          scope={<Chip>{common.scope(tenantName)}</Chip>}
          effect={t.releaseEffect}
          consequences={[
            t.releaseConsequenceClients,
            isUnderBaseDomain(releasing, baseDomain)
              ? t.releaseConsequenceUnder(baseDomain)
              : t.releaseConsequenceOutside,
          ]}
          confirmLabel={t.releaseConfirm}
          target={{ kind: "single", name: releasing }}
          typed="always"
          showMatchStatus={false}
          impact={{
            tenantCount: 1,
            cachedItemCount: 0,
            credentialLastUsedAt: null,
          }}
          error={
            error ? (
              <InlineAlert tone="error" insertion="dynamic">
                {error}
              </InlineAlert>
            ) : null
          }
          onError={(e) =>
            setError(
              t.releaseFailed(
                releasing,
                failureReason(e, (x) => describe(x).reason),
              ),
            )
          }
          onConfirm={async () => {
            await release.mutateAsync(releasing);
            toast.success(t.released(releasing));
            setReleasing(null);
          }}
        />
      ) : null}
    </>
  );
}
