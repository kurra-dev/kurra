import { useMemo, useState, type ReactNode } from "react";

import { CodeBlock } from "@/components/code-block";
import { Field, FieldDescription, FieldLabel } from "@/components/field";
import {
  Panel,
  PanelBody,
  PanelDescription,
  PanelHeader,
  PanelTitle,
} from "@/components/panel";
import { Switch } from "@/components/switch";
import { TextInput } from "@/components/text-input";

import type { TenantBucket } from "../../lib/types-storage";
import { looksLikeCidr } from "../registry-common/cidr";
import {
  SIGNATURE_AGE_DEFAULT_SECONDS,
  composeBucketPolicy,
  parseCidrs,
  parseMaxAge,
} from "./storage-model";
import { useStorageMessages } from "./storage.messages";

/**
 * The two AWS documents of an assume-role setup, ready to paste, and optional rules added to the bucket policy on the page:
 * a maximum age for signed links and the network ranges they may be used from. Composed here from the generated policy;
 * nothing is saved or sent. `description` replaces the panel's usual one.
 */
export function StoragePolicies({
  bucket,
  description,
}: {
  bucket: TenantBucket;
  description?: ReactNode;
}) {
  const t = useStorageMessages();
  const [ageOn, setAgeOn] = useState(false);
  const [ageText, setAgeText] = useState(String(SIGNATURE_AGE_DEFAULT_SECONDS));
  const [cidrOn, setCidrOn] = useState(false);
  const [cidrText, setCidrText] = useState("");

  const age = parseMaxAge(ageText);
  const ageProblem = ageOn && (age === "invalid" || age === undefined);
  const cidrs = parseCidrs(cidrText);
  const cidrProblem =
    cidrOn && (cidrs.length === 0 || !cidrs.every(looksLikeCidr));

  const policy = useMemo(
    () =>
      composeBucketPolicy(bucket.bucket_policy ?? "", bucket.bucket, {
        maxAgeSeconds:
          ageOn && typeof age === "number" ? age : undefined,
        cidrs: cidrOn && !cidrProblem ? cidrs : [],
      }),
    // `cidrs` is derived from `cidrText`, so the text is the dependency.
    // eslint-disable-next-line react-hooks/exhaustive-deps
    [bucket.bucket_policy, bucket.bucket, ageOn, age, cidrOn, cidrText, cidrProblem],
  );

  return (
    <Panel aria-label={t.policiesTitle} data-slot="storage-policies">
      <PanelHeader>
        <PanelTitle>{t.policiesTitle}</PanelTitle>
        <PanelDescription>
          {description ?? t.policiesDescription}
        </PanelDescription>
      </PanelHeader>
      <PanelBody className="grid gap-6">
        <section className="grid gap-2" aria-labelledby="storage-trust">
          <h3 id="storage-trust" className="m-0 text-body-strong text-fg-default">
            {t.trustPolicyTitle}
          </h3>
          <CodeBlock
            label={t.trustPolicyLabel}
            code={bucket.trust_policy ?? ""}
            language="json"
            lineNumbers="off"
          />
        </section>

        <section className="grid gap-2" aria-labelledby="storage-bucket-policy">
          <h3
            id="storage-bucket-policy"
            className="m-0 text-body-strong text-fg-default"
          >
            {t.bucketPolicyTitle}
          </h3>
          <CodeBlock
            label={t.bucketPolicyLabel}
            code={policy}
            language="json"
            lineNumbers="off"
          />
        </section>

        <section className="grid gap-3" aria-labelledby="storage-conditions">
          <h3
            id="storage-conditions"
            className="m-0 text-body-strong text-fg-default"
          >
            {t.conditionsTitle}
          </h3>
          <p className="m-0 text-small text-fg-muted">{t.conditionsNote}</p>
          <Switch
            checked={ageOn}
            onCheckedChange={setAgeOn}
            description={t.maxAgeHelp}
          >
            {t.maxAgeSwitch}
          </Switch>
          {ageOn ? (
            <Field error={ageProblem ? t.maxAgeInvalid : undefined}>
              <FieldLabel>{t.maxAgeLabel}</FieldLabel>
              <TextInput
                value={ageText}
                onValueChange={setAgeText}
                inputMode="numeric"
                autoComplete="off"
              />
            </Field>
          ) : null}
          <Switch
            checked={cidrOn}
            onCheckedChange={setCidrOn}
            description={t.cidrHelp}
          >
            {t.cidrSwitch}
          </Switch>
          {cidrOn ? (
            <Field
              error={
                cidrProblem
                  ? cidrs.length === 0
                    ? t.cidrRequired
                    : t.cidrInvalid
                  : undefined
              }
            >
              <FieldLabel>{t.cidrLabel}</FieldLabel>
              <TextInput
                value={cidrText}
                onValueChange={setCidrText}
                identifier
                inputMode="text"
                autoComplete="off"
              />
              <FieldDescription>{t.cidrFieldHelp}</FieldDescription>
            </Field>
          ) : null}
        </section>
      </PanelBody>
    </Panel>
  );
}
