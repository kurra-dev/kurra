import { useRef, useState, type ReactNode } from "react";
import { Trans } from "@lingui/react/macro";

import { AffixInput } from "@/components/affix-input";
import { Chip } from "@/components/chip-scoped-label";
import { CodeBlock } from "@/components/code-block";
import {
  CreateEditField,
  type CreateEditResult,
  type FormErrors,
  type NavigationBlocker,
} from "@/components/create-edit-form";
import { FieldDescription, FieldLabel } from "@/components/field";
import { Link } from "@/components/link";
import { NumberInput } from "@/components/number-input";
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
} from "@/components/select";
import { Switch } from "@/components/switch";
import { TextInput } from "@/components/text-input";

import { useApiErrorCopy } from "../../lib/api-error-copy";
import {
  useCreateRegistry,
  useDeliveryCapabilities,
  useDiscovery,
  useHostnameChallenge,
} from "../../lib/queries/registries";
import type {
  CreateRegistryInput,
  Registry,
  RegistryKind,
  UpstreamCredential,
} from "../../lib/types-registries";
import { offeredChoices, pickChoice } from "./choices";
import { copyFor, useCreateMessages } from "./create-copy";
import { CREATE_FIELD_COUNT, settingName } from "./form-fields";
import { RegistryFormShell } from "./form-shell";
import {
  dnsLines,
  isUnderBaseDomain,
  needsDnsRecord,
  normalizeHostname,
  platformHostname,
  slugFromHostname,
  validateHostname,
} from "./hostnames-model";
import { useHostnamesMessages } from "./hostnames.messages";
import { useRegistryCommonMessages } from "./registry-common.messages";
import {
  addressingFor,
  credentialLabel,
  validateDisplayName,
  validateRetention,
  validateSlug,
  validateUpstreamUrl,
} from "./registry-model";
import { serverError } from "./server-error";
import { SettingControl } from "./setting-control";
import { DELIVERY_KEY, INHERIT, deliveryField } from "./settings-model";
import { useCreateCapability, useDeliveryContext } from "./use-delivery";

const NONE = "none";
const HOMEBREW_UPSTREAM = "https://ghcr.io";

export interface CreateRegistryFormProps {
  kind: RegistryKind;
  open: boolean;
  onOpenChange: (open: boolean) => void;
  /** The chosen ecosystem (`new` in the URL); an unknown value falls back to the first. */
  choice: string | undefined;
  onChoiceChange: (id: string) => void;
  tenantId: string;
  tenantName: string;
  /** Mirrors: the tenant's credentials; undefined when this person cannot list them. */
  credentials?: readonly UpstreamCredential[] | undefined;
  credentialsHref?: string | undefined;
  /** Mirrors: where private networks are allowed (organization settings), when this person may change it. */
  allowlistHref?: string | undefined;
  /** Where the tenant's object storage is set up, for the delivery mode help. */
  storageHref?: string | undefined;
  /** The router's blocker, for the page form's unsaved-changes guard. */
  navigationBlocker?: NavigationBlocker | undefined;
  /** The new registry, after the form has closed. */
  onCreated: (created: Registry) => void;
}

const text = (v: FormDataEntryValue | null) => (typeof v === "string" ? v : "");

/**
 * The Add form for both kinds: an ecosystem choice first, then the name, the slug (immutable, never reused: said before
 * submit), either the upstream and credential (a mirror) or the retention and strict mode (a hosted registry), and the delivery
 * mode. Both have six controls, so the form is a page (CEF-01). The ecosystem's other settings are edited after creation.
 */
export function CreateRegistryForm({
  kind,
  open,
  onOpenChange,
  choice,
  onChoiceChange,
  tenantId,
  tenantName,
  credentials,
  credentialsHref,
  allowlistHref,
  storageHref,
  navigationBlocker,
  onCreated,
}: CreateRegistryFormProps) {
  const create = useCreateRegistry(tenantId);
  const m = useCreateMessages();
  const hm = useHostnamesMessages();
  const common = useRegistryCommonMessages();
  const describe = useApiErrorCopy();
  const copy = copyFor(m, kind);
  const capabilities = useDeliveryCapabilities();
  const offered = offeredChoices(kind, capabilities.data);
  const selected = pickChoice(choice, offered);
  const addressing = addressingFor(selected.ecosystem, selected.settings);
  // The server accepts only this upstream for a Homebrew mirror.
  const pinned =
    selected.ecosystem === "homebrew" ? HOMEBREW_UPSTREAM : undefined;
  const capability = useCreateCapability(selected.ecosystem, kind, addressing);
  const delivery = deliveryField(useDeliveryContext(tenantId, capability));
  const [slug, setSlug] = useState("");
  const [customHost, setCustomHost] = useState("");
  const created = useRef<Registry | null>(null);
  const mirror = kind === "mirror";
  const hostnameAddressed = addressing === "hostname";
  const discovery = useDiscovery();
  const baseDomain = discovery.data?.registry_base_domain ?? "";
  // Only a deployment that answered with no base domain is known to lack one; until then the server decides on save.
  const noBaseDomain = discovery.isSuccess && baseDomain === "";
  // Path registries are served on the instance's public base URL; the browser's own origin stands in until it is known.
  const origin = discovery.data?.base_url ?? window.location.origin;
  const urlHint = hostnameAddressed
    ? m.hostnameAddress(
        discovery.data?.registry_scheme ?? "https",
        slug,
        baseDomain,
      )
    : m.pathAddress(origin, selected.ecosystem, slug);

  // A custom hostname makes the slug optional: the server derives it, and that platform hostname is the DNS target.
  const verify = discovery.data?.registry_hostname_verify ?? "cname";
  const customTyped = normalizeHostname(customHost);
  const customProblem =
    customTyped && hostnameAddressed
      ? validateHostname(customTyped, baseDomain)
      : null;
  const customUsable = customTyped !== "" && customProblem === null;
  const platform = platformHostname(
    slug || (customUsable ? slugFromHostname(customTyped) : ""),
    baseDomain,
  );
  const showDns =
    hostnameAddressed &&
    customUsable &&
    needsDnsRecord(customTyped, baseDomain, verify);
  const challenge = useHostnameChallenge(tenantId, showDns);
  const customAddress = `${discovery.data?.registry_scheme ?? "https"}://${customTyped}`;
  const customDescription = !customUsable
    ? hm.customDescriptionEmpty
    : isUnderBaseDomain(customTyped, baseDomain)
      ? hm.customDescriptionBase(customAddress)
      : hm.customDescriptionOutside(customAddress);

  const validate = (values: FormData): FormErrors => {
    const errors: Record<string, ReactNode> = {};
    const name = text(values.get("display_name"));
    if (name && validateDisplayName(name) === "too-long")
      errors.display_name = m.nameTooLong;
    const typedHost = hostnameAddressed ? text(values.get("hostname")) : "";
    if (typedHost.trim()) {
      const problem = validateHostname(typedHost, baseDomain);
      if (problem) errors.hostname = hm.problem(problem, baseDomain);
    }
    // With a custom hostname the slug may be left empty; one that is typed is still checked.
    const slugText = text(values.get("slug"));
    const slugProblem =
      slugText === "" && typedHost.trim()
        ? null
        : validateSlug(slugText, addressing);
    if (slugProblem)
      errors.slug = m.slugProblem(slugProblem, hostnameAddressed);
    if (mirror) {
      const p = validateUpstreamUrl(text(values.get("upstream_url")));
      if (p)
        errors.upstream_url =
          p === "required"
            ? m.upstreamUrlRequired
            : p === "too-long"
              ? m.upstreamUrlTooLong
              : m.upstreamUrlInvalid;
    } else if (validateRetention(text(values.get("retention_days"))))
      errors.retention_days = m.retentionInvalid;
    return errors;
  };

  const onSubmit = async (values: FormData): Promise<CreateEditResult> => {
    const name = text(values.get("display_name")).trim();
    const credentialId = text(values.get("upstream_credential_id"));
    const retention = text(values.get("retention_days")).trim();
    // Inherit sends no key: the registry then follows the tenant's delivery mode.
    const mode =
      delivery.type === "select" && delivery.disabled
        ? INHERIT
        : text(values.get(settingName(DELIVERY_KEY))) || INHERIT;
    const settings = {
      ...selected.settings,
      ...(mode !== INHERIT ? { [DELIVERY_KEY]: mode } : {}),
    };
    const slugValue = text(values.get("slug")).trim();
    const hostnameValue = hostnameAddressed
      ? normalizeHostname(text(values.get("hostname")))
      : "";
    const input: CreateRegistryInput = {
      ecosystem: selected.ecosystem,
      kind,
      // Left empty beside a custom hostname, the server derives it from the hostname.
      ...(slugValue ? { slug: slugValue } : {}),
      ...(hostnameValue ? { hostname: hostnameValue } : {}),
      ...(name ? { display_name: name } : {}),
      ...(Object.keys(settings).length > 0 ? { settings } : {}),
      ...(mirror
        ? {
            upstream_url: text(values.get("upstream_url")).trim(),
            ...(credentialId && credentialId !== NONE
              ? { upstream_credential_id: credentialId }
              : {}),
          }
        : {
            ...(retention ? { retention_days: Number(retention) } : {}),
            // On is the default: only turning it off is sent.
            ...(values.get("strict_mode") === "on"
              ? {}
              : { strict_mode: false }),
          }),
    };
    try {
      const row = await create.mutateAsync(input);
      created.current = row;
      return { ok: true, message: copy.created(row.display_name) };
    } catch (error) {
      return {
        ok: false,
        error: serverError(error, copy.failed, allowlistHref, {
          m,
          reasonOf: (e) => describe(e).reason,
        }),
      };
    }
  };

  return (
    <RegistryFormShell
      open={open}
      onOpenChange={(next) => {
        if (!next) {
          setSlug("");
          setCustomHost("");
        }
        onOpenChange(next);
      }}
      title={copy.title}
      description={copy.description}
      scope={<Chip>{common.scope(tenantName)}</Chip>}
      fieldCount={CREATE_FIELD_COUNT}
      submitLabel={copy.submit}
      validate={validate}
      onSubmit={onSubmit}
      onSuccess={() => {
        if (created.current) onCreated(created.current);
      }}
      {...(navigationBlocker ? { navigationBlocker } : {})}
      {...(hostnameAddressed && noBaseDomain
        ? { unavailable: { reason: m.noBaseDomainReason } }
        : {})}
    >
      <CreateEditField name="ecosystem" required>
        <FieldLabel>{m.ecosystemLabel}</FieldLabel>
        <Select
          name="ecosystem"
          value={selected.id}
          onValueChange={(v) => {
            if (v) onChoiceChange(v);
          }}
        >
          <SelectTrigger />
          <SelectContent>
            {offered.map((c) => {
              const blocked =
                noBaseDomain &&
                addressingFor(c.ecosystem, c.settings) === "hostname";
              return (
                <SelectItem key={c.id} value={c.id} disabled={blocked}>
                  {blocked ? m.noBaseDomainOption(c.label) : c.label}
                </SelectItem>
              );
            })}
          </SelectContent>
        </Select>
        {hostnameAddressed ? (
          <FieldDescription>
            {noBaseDomain ? m.noBaseDomain : m.hostnameNote}
          </FieldDescription>
        ) : null}
      </CreateEditField>

      <CreateEditField name="display_name">
        <FieldLabel>{m.nameLabel}</FieldLabel>
        <TextInput name="display_name" autoComplete="off" inputMode="text" />
        <FieldDescription>{m.nameDescription}</FieldDescription>
      </CreateEditField>

      <CreateEditField
        name="slug"
        required={!(hostnameAddressed && customTyped)}
      >
        <FieldLabel>
          {hostnameAddressed ? m.hostnameLabel : m.slugLabel}
        </FieldLabel>
        {/* One component for both addressings, so switching ecosystem keeps what was typed. */}
        <AffixInput
          name="slug"
          identifier
          autoComplete="off"
          inputMode="text"
          onValueChange={setSlug}
          {...(hostnameAddressed
            ? baseDomain
              ? { trailing: `.${baseDomain}` }
              : {}
            : {
                leading: `${origin}/${selected.ecosystem}/`,
                trailing: "/",
              })}
        />
        <FieldDescription>
          {hostnameAddressed
            ? m.hostnameDescription(urlHint)
            : m.slugDescription(urlHint)}
          {hostnameAddressed && customTyped ? ` ${hm.slugOptional}` : ""}
        </FieldDescription>
      </CreateEditField>

      {hostnameAddressed ? (
        <CreateEditField name="hostname">
          <FieldLabel>{hm.customLabel}</FieldLabel>
          <TextInput
            name="hostname"
            identifier
            autoComplete="off"
            inputMode="text"
            placeholder={hm.customPlaceholder}
            onValueChange={setCustomHost}
          />
          <FieldDescription>{customDescription}</FieldDescription>
        </CreateEditField>
      ) : null}

      {/* Beside the field, not inside it: a field shows its error after its last child, which would put it below this. */}
      {showDns ? (
        <div className="flex flex-col gap-2">
          <span className="text-body-strong">{hm.dnsTitle}</span>
          {platform ? (
            <CodeBlock
              code={dnsLines(customTyped, platform, challenge.data)}
              label={hm.dnsRecordLabel}
              lineNumbers="off"
              defaultWrap
            />
          ) : (
            <span className="text-small text-fg-muted">{hm.dnsNeedsSlug}</span>
          )}
          <span className="text-small text-fg-muted">{hm.dnsExplain}</span>
        </div>
      ) : null}

      {mirror ? (
        <>
          <CreateEditField name="upstream_url" required>
            <FieldLabel>{m.upstreamUrlLabel}</FieldLabel>
            <TextInput
              // A new choice starts the field again, so a pinned upstream comes and goes with its ecosystem.
              key={selected.ecosystem}
              name="upstream_url"
              identifier
              autoComplete="off"
              inputMode="url"
              {...(pinned ? { defaultValue: pinned, readOnly: true } : {})}
            />
            <FieldDescription>
              {pinned ? m.upstreamUrlHomebrew : m.upstreamUrlDescription}
            </FieldDescription>
          </CreateEditField>
          <CreateEditField name="upstream_credential_id">
            <FieldLabel>{m.credentialLabel}</FieldLabel>
            <Select
              name="upstream_credential_id"
              defaultValue={NONE}
              disabled={credentials === undefined}
            >
              <SelectTrigger />
              <SelectContent>
                <SelectItem value={NONE}>{m.credentialNone}</SelectItem>
                {(credentials ?? []).map((c) => (
                  <SelectItem key={c.id} value={c.id}>
                    {credentialLabel(c)}
                  </SelectItem>
                ))}
              </SelectContent>
            </Select>
            <FieldDescription>
              {credentials === undefined ? (
                <Trans
                  id="registry-common.create.credential-hidden"
                  comment="Helper text of the upstream credential field when the person can't list upstream credentials. The code part is a permission key, shown as written."
                >
                  Listing upstream credentials requires the{" "}
                  <code className="text-mono">credentials:read</code>{" "}
                  permission. Add the mirror now and attach an upstream
                  credential later, or ask an admin.
                </Trans>
              ) : (
                <>
                  {m.credentialDescription}{" "}
                  {credentialsHref ? (
                    <Link href={credentialsHref}>{m.credentialsLink}</Link>
                  ) : null}
                </>
              )}
            </FieldDescription>
          </CreateEditField>
        </>
      ) : (
        <CreateEditField name="retention_days">
          <FieldLabel>{m.retentionLabel}</FieldLabel>
          <NumberInput
            name="retention_days"
            defaultValue={30}
            min={1}
            max={3650}
            unit={m.retentionUnit}
          />
          <FieldDescription>{m.retentionDescription}</FieldDescription>
        </CreateEditField>
      )}

      {/* Its options depend on the ecosystem, so a new choice starts it again from Inherit. */}
      <SettingControl
        key={selected.id}
        field={delivery}
        settings={{}}
        storageHref={storageHref}
      />
      {!mirror ? (
        <CreateEditField name="strict_mode">
          <Switch name="strict_mode" defaultChecked description={m.strictHelp}>
            {m.strictLabel}
          </Switch>
        </CreateEditField>
      ) : null}
    </RegistryFormShell>
  );
}
