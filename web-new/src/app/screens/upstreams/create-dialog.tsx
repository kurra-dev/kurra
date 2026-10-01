import { useRef, useState, type ReactNode } from "react";

import { Card, CardGroup } from "@/components/card";
import { Chip } from "@/components/chip-scoped-label";
import {
  CreateEditDialog,
  CreateEditField,
  type CreateEditResult,
  type FormErrors,
} from "@/components/create-edit-form";
import { EcosystemTile } from "@/components/ecosystem-tile";
import { FieldDescription, FieldLabel } from "@/components/field";
import { FormLayoutLegend, FormLayoutSection } from "@/components/form-layout";
import { Link } from "@/components/link";
import { Radio, RadioGroup } from "@/components/radio";
import { TextInput } from "@/components/text-input";

import { APIError } from "../../lib/api";
import { useCreateUpstream } from "../../lib/queries/upstreams";
import type {
  CreateUpstreamInput,
  SlugUpstreamKind,
  UpstreamEcosystem,
} from "../../lib/types-upstreams";
import { tileProps } from "../package-detail/ecosystem";
import {
  ADD_ORDER,
  NAME_MAX,
  SLUG_MAX,
  hasKind,
  usesHostname,
  validateBase,
  validateHostname,
  validateName,
  validateSlug,
  validateUpstreamHost,
  type FieldProblem,
} from "./upstreams-model";
import { upstreamsMessages as t } from "./upstreams.messages";

/** Copied into a published row, which the server requires but never reads (the old console did the same). */
const PUBLISHED_PLACEHOLDER_BASE = "https://example.com";

export interface CreateUpstreamDialogProps {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  /** The chosen ecosystem (the URL's `ecosystem`); anything unknown falls back to Docker. */
  ecosystem: UpstreamEcosystem;
  onEcosystemChange: (ecosystem: UpstreamEcosystem) => void;
  tenantId: string;
  tenantName: string;
  /** Whether the plan allows published (self-hosted) repositories; undefined while it loads. */
  privateRegistry: boolean | undefined;
  /** Where private networks are allowed (organization settings), when this person may change it. */
  allowlistHref: string | undefined;
  /** The new row's id and ecosystem, after the dialog has closed. */
  onCreated: (created: { id: string; ecosystem: UpstreamEcosystem }) => void;
}

const reasonOf = (error: unknown) =>
  error instanceof Error && error.message ? error.message : t.reasonFallback;

const problemText: Record<
  string,
  Partial<Record<Exclude<FieldProblem, null>, ReactNode>>
> = {
  name: { required: t.nameRequired, "too-long": t.nameTooLong(NAME_MAX) },
  hostname: {
    required: t.hostnameRequired,
    invalid: t.hostnameInvalid,
    "too-long": t.hostnameInvalid,
  },
  upstream_host: {
    required: t.upstreamHostRequired,
    invalid: t.upstreamHostInvalid,
    "too-long": t.upstreamHostInvalid,
  },
  slug: {
    required: t.slugRequired,
    invalid: t.slugInvalid,
    "too-long": t.slugTooLong(SLUG_MAX),
  },
  upstream_base: {
    required: t.baseRequired,
    invalid: t.baseInvalid,
    "too-long": t.baseInvalid,
  },
};

const text = (v: FormDataEntryValue | null) => (typeof v === "string" ? v : "");

/** What the server's refusal of a well-formed address means: kurra will not fetch from it (SSRF guard). */
function ssrfNode(allowlistHref: string | undefined): ReactNode {
  return (
    <>
      {t.ssrfHelp}{" "}
      {allowlistHref ? (
        <Link href={allowlistHref}>{t.ssrfAllowlistLink}</Link>
      ) : (
        t.ssrfAllowlistPlain
      )}
    </>
  );
}

/** Server refusals shown on the field they name (a 422's `details`, a 409's taken name); quota and the rest stay in the summary. */
function serverError(
  error: unknown,
  ecosystem: UpstreamEcosystem,
  allowlistHref: string | undefined,
): { message: ReactNode; fields?: FormErrors } {
  if (!(error instanceof APIError))
    return { message: t.createFailed(reasonOf(error)) };
  if (error.status === 409) {
    const field = usesHostname(ecosystem) ? "hostname" : "slug";
    return {
      message: t.createFailed(error.message),
      fields: {
        [field]: usesHostname(ecosystem) ? t.hostnameTaken : t.slugTaken,
      },
    };
  }
  if (error.status === 422 && error.details?.length) {
    const fields: Record<string, ReactNode> = {};
    for (const d of error.details) {
      if (d.field === "upstream_host" || d.field === "upstream_base")
        // The same checks passed here, so the server refused the address itself: it must be public and resolvable.
        fields[d.field] = ssrfNode(allowlistHref);
      else if (d.field in problemText)
        fields[d.field] =
          d.field === "hostname"
            ? t.hostnameInvalid
            : d.field === "slug"
              ? t.slugInvalid
              : d.message;
    }
    return {
      message: t.createFailed(error.message),
      ...(Object.keys(fields).length ? { fields } : {}),
    };
  }
  if (error.status === 403 && error.code === "quota_exceeded")
    return { message: t.quotaExceeded(error.message) };
  return { message: t.createFailed(reasonOf(error)) };
}

/**
 * The Add dialog (CEF-01: at most five controls): an ecosystem choice first (choice cards with the ecosystem tile, ECO-03),
 * then the fields that ecosystem needs. Nothing secret is asked for: the credential is attached afterwards.
 */
export function CreateUpstreamDialog({
  open,
  onOpenChange,
  ecosystem,
  onEcosystemChange,
  tenantId,
  tenantName,
  privateRegistry,
  allowlistHref,
  onCreated,
}: CreateUpstreamDialogProps) {
  const create = useCreateUpstream(tenantId);
  const [slug, setSlug] = useState("");
  const [kind, setKind] = useState<SlugUpstreamKind>("mirror");
  const created = useRef<{ id: string; ecosystem: UpstreamEcosystem } | null>(
    null,
  );
  const mirror = !hasKind(ecosystem) || kind === "mirror";
  const fieldCount = hasKind(ecosystem) ? (mirror ? 5 : 4) : 4;

  const validate = (values: FormData): FormErrors => {
    const errors: Record<string, ReactNode> = {};
    const check = (field: string, problem: FieldProblem) => {
      if (problem) errors[field] = problemText[field]?.[problem];
    };
    check("name", validateName(text(values.get("name"))));
    if (usesHostname(ecosystem)) {
      check("hostname", validateHostname(text(values.get("hostname")).trim()));
      check(
        "upstream_host",
        validateUpstreamHost(text(values.get("upstream_host")).trim()),
      );
    } else {
      check("slug", validateSlug(text(values.get("slug"))));
      if (mirror)
        check(
          "upstream_base",
          validateBase(text(values.get("upstream_base")).trim()),
        );
    }
    return errors;
  };

  const onSubmit = async (values: FormData): Promise<CreateEditResult> => {
    const name = text(values.get("name")).trim();
    let input: CreateUpstreamInput;
    if (ecosystem === "docker" || ecosystem === "helm")
      input = {
        ecosystem,
        name,
        hostname: text(values.get("hostname")).trim(),
        upstream_host: text(values.get("upstream_host")).trim(),
      };
    else if (ecosystem === "apt")
      input = {
        ecosystem,
        name,
        slug: text(values.get("slug")),
        upstream_base: text(values.get("upstream_base")).trim(),
      };
    else
      input = {
        ecosystem,
        name,
        slug: text(values.get("slug")),
        kind,
        upstream_base:
          kind === "mirror"
            ? text(values.get("upstream_base")).trim()
            : PUBLISHED_PLACEHOLDER_BASE,
      };
    try {
      const row = await create.mutateAsync(input);
      created.current = { id: row.id, ecosystem };
      return { ok: true, message: t.addAnotherCreated(name) };
    } catch (error) {
      return { ok: false, error: serverError(error, ecosystem, allowlistHref) };
    }
  };

  return (
    <CreateEditDialog
      open={open}
      onOpenChange={(next) => {
        if (!next) {
          setSlug("");
          setKind("mirror");
        }
        onOpenChange(next);
      }}
      title={t.addTitle}
      description={t.addDescription}
      scope={<Chip>{t.addScope(tenantName)}</Chip>}
      fieldCount={fieldCount}
      submitLabel={t.addSubmit}
      validate={validate}
      onSubmit={onSubmit}
      onSuccess={() => {
        if (created.current) onCreated(created.current);
      }}
      size="lg"
    >
      <FormLayoutSection>
        <FormLayoutLegend>{t.ecosystemGroup}</FormLayoutLegend>
        <CardGroup
          variant="choice"
          name="ecosystem"
          aria-label={t.ecosystemGroup}
          value={ecosystem}
          onValueChange={(v) => {
            if (v && (ADD_ORDER as readonly string[]).includes(v))
              onEcosystemChange(v as UpstreamEcosystem);
          }}
        >
          {ADD_ORDER.map((e) => (
            <Card
              key={e}
              variant="choice"
              value={e}
              title={t.ecosystemChoice[e].title}
              description={t.ecosystemChoice[e].description}
              leading={
                <EcosystemTile {...tileProps(e)} variant="glyph" size="lg" />
              }
            />
          ))}
        </CardGroup>
      </FormLayoutSection>

      <CreateEditField name="name" required>
        <FieldLabel>{t.nameLabel}</FieldLabel>
        <TextInput name="name" autoComplete="off" inputMode="text" />
        <FieldDescription>{t.nameDescription}</FieldDescription>
      </CreateEditField>

      {usesHostname(ecosystem) ? (
        <>
          <CreateEditField name="hostname" required>
            <FieldLabel>{t.hostnameLabel}</FieldLabel>
            <TextInput
              name="hostname"
              identifier
              autoComplete="off"
              inputMode="url"
            />
            <FieldDescription>{t.hostnameDescription}</FieldDescription>
          </CreateEditField>
          <CreateEditField name="upstream_host" required>
            <FieldLabel>{t.upstreamHostLabel}</FieldLabel>
            <TextInput
              name="upstream_host"
              identifier
              autoComplete="off"
              inputMode="url"
            />
            <FieldDescription>{t.upstreamHostDescription}</FieldDescription>
          </CreateEditField>
        </>
      ) : (
        <>
          <CreateEditField name="slug" required>
            <FieldLabel>{t.slugLabel}</FieldLabel>
            <TextInput
              name="slug"
              identifier
              autoComplete="off"
              inputMode="text"
              onValueChange={setSlug}
            />
            <FieldDescription>
              {t.slugDescription(ecosystem, slug)}
            </FieldDescription>
          </CreateEditField>
          {hasKind(ecosystem) ? (
            <FormLayoutSection>
              <FormLayoutLegend>{t.kindGroup}</FormLayoutLegend>
              <RadioGroup
                name="kind"
                aria-label={t.kindGroup}
                value={kind}
                onValueChange={(v) =>
                  setKind(v === "published" ? "published" : "mirror")
                }
              >
                <Radio value="mirror" description={t.kindMirrorDescription}>
                  {t.kindMirror}
                </Radio>
                <Radio
                  value="published"
                  description={t.kindPublishedDescription}
                  {...(privateRegistry === false
                    ? { unavailable: { reason: t.kindPublishedLocked } }
                    : {})}
                >
                  {t.kindPublished}
                </Radio>
              </RadioGroup>
            </FormLayoutSection>
          ) : null}
          {mirror ? (
            <CreateEditField name="upstream_base" required>
              <FieldLabel>{t.baseLabel}</FieldLabel>
              <TextInput
                name="upstream_base"
                identifier
                autoComplete="off"
                inputMode="url"
              />
              <FieldDescription>{t.baseDescription}</FieldDescription>
            </CreateEditField>
          ) : null}
        </>
      )}
      <p className="m-0 text-small text-fg-muted">{t.secretsNote}</p>
    </CreateEditDialog>
  );
}
