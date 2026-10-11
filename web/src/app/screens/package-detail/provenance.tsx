import { Fragment, type ReactNode } from "react";

import {
  DescriptionList,
  DescriptionListItem,
} from "@/components/description-list";
import { Icon } from "@/components/icon";
import { Link } from "@/components/link";

import type {
  ArtifactDetail,
  Provenance,
} from "../../lib/types-package-detail";
import {
  usePackageDetailMessages,
  type PackageDetailMessages,
} from "./package-detail.messages";
import { Section, Time } from "./parts";
import {
  bareUrl,
  httpsHref,
  platformOf,
  provenanceOf,
  runnerOf,
  SHORT_COMMIT,
  statementOf,
} from "./provenance-facts";

/**
 * Where and how the file was built, from its verified signed attestation, as a flow: the source it was built from,
 * then the pipeline that ran, then the attestation that signs the result. It is there only when a verified
 * attestation names those facts, so a file with none shows no panel at all. Every value is read from the signer's
 * certificate and shown as text; a link is made only for an https URL.
 */
export function ProvenanceSection({ artifact }: { artifact: ArtifactDetail }) {
  const p = provenanceOf(artifact);
  return p ? <ProvenancePanel p={p} /> : null;
}

function platformName(
  issuer: string | undefined,
  t: PackageDetailMessages,
): string | undefined {
  const platform = platformOf(issuer);
  if (!platform) return undefined;
  switch (platform.kind) {
    case "github_actions":
      return t.provPlatformGithubActions;
    case "gitlab":
      return t.provPlatformGitlab;
    case "other":
      return platform.host;
  }
}

function runnerName(
  runner: string | undefined,
  t: PackageDetailMessages,
): string | undefined {
  const r = runnerOf(runner);
  if (!r) return undefined;
  switch (r.kind) {
    case "github_hosted":
      return t.provRunnerGithubHosted;
    case "self_hosted":
      return t.provRunnerSelfHosted;
    case "other":
      return r.raw;
  }
}

function statementName(
  predicateType: string | undefined,
  t: PackageDetailMessages,
): string | undefined {
  const s = statementOf(predicateType);
  if (!s) return undefined;
  switch (s.kind) {
    case "pypi_publish":
      return t.provStatementPypiPublish;
    case "slsa":
      return t.provStatementSlsa(s.version);
    case "other":
      return s.raw;
  }
}

/** A path or URL that wraps after a slash rather than in the middle of a word. */
function Breakable({ text }: { text: string }) {
  const parts = text.split("/");
  return (
    <>
      {parts.map((part, i) => (
        <Fragment key={i}>
          {part}
          {i < parts.length - 1 ? (
            <>
              /<wbr />
            </>
          ) : null}
        </Fragment>
      ))}
    </>
  );
}

/** Text, or a link to `href` when it is an https URL. */
function MaybeLink({
  href,
  mono,
  children,
}: {
  href: string | undefined;
  mono?: boolean;
  children: ReactNode;
}) {
  const safe = httpsHref(href);
  if (!safe) return <>{children}</>;
  return (
    <Link href={safe} external mono={mono}>
      {children}
    </Link>
  );
}

// The flow is a row once the panel is 640px wide (three cards of about 190px each, joined by 24px connectors) and a
// column below that, with the connectors turned to point down. The panel's own width decides, not the pane's: the
// sidebar takes a share of the pane from 1100px.
const connectorClass =
  "pointer-events-none absolute inset-x-0 -top-6 flex h-6 items-center justify-center text-fg-muted " +
  "@min-[640px]/prov:inset-x-auto @min-[640px]/prov:inset-y-0 @min-[640px]/prov:-left-6 @min-[640px]/prov:h-auto @min-[640px]/prov:w-6";

/** One step of the flow: a titled card, joined to the one before it by a connector. */
function FlowStep({
  title,
  caption,
  joined,
  children,
}: {
  title: string;
  caption: string;
  /** True for every step after the first. */
  joined: boolean;
  children: ReactNode;
}) {
  return (
    <li className="relative flex min-w-0 flex-1 flex-col rounded-panel border border-border-default bg-bg-surface p-4">
      {joined ? (
        <span aria-hidden="true" className={connectorClass}>
          <Icon
            name="chevron-right"
            size={16}
            className="rotate-90 @min-[640px]/prov:rotate-0"
          />
        </span>
      ) : null}
      <h4 className="m-0 text-body-strong text-fg-default">{title}</h4>
      <p className="m-0 mb-2 text-small text-fg-muted">{caption}</p>
      <DescriptionList variant="stacked">{children}</DescriptionList>
    </li>
  );
}

function ProvenancePanel({ p }: { p: Provenance }) {
  const t = usePackageDetailMessages();
  const platform = platformName(p.issuer, t);
  const runner = runnerName(p.runner, t);
  const statement = statementName(p.predicate_type, t);
  const runHref = httpsHref(p.run_url);
  const repoHref = httpsHref(p.repository);

  const steps: {
    key: string;
    title: string;
    caption: string;
    rows: ReactNode;
  }[] = [];
  if (repoHref || p.ref || p.commit) {
    steps.push({
      key: "source",
      title: t.provGroupSource,
      caption: t.provStepSource,
      rows: (
        <>
          {repoHref && p.repository ? (
            <DescriptionListItem term={t.provTermRepository}>
              <Link href={repoHref} external>
                <Breakable text={bareUrl(p.repository)} />
              </Link>
            </DescriptionListItem>
          ) : null}
          {p.ref ? (
            <DescriptionListItem term={t.provTermRef} mono>
              {p.ref}
            </DescriptionListItem>
          ) : null}
          {p.commit ? (
            <DescriptionListItem
              term={t.provTermCommit}
              mono
              copy={{ value: p.commit, label: t.provCopyCommit }}
            >
              <MaybeLink href={p.commit_url} mono>
                {p.commit.slice(0, SHORT_COMMIT)}
              </MaybeLink>
            </DescriptionListItem>
          ) : null}
        </>
      ),
    });
  }
  if (platform || p.workflow || p.trigger || runner || runHref) {
    steps.push({
      key: "build",
      title: t.provGroupBuild,
      caption: t.provStepBuild,
      rows: (
        <>
          {platform ? (
            <DescriptionListItem term={t.provTermPlatform}>
              {platform}
            </DescriptionListItem>
          ) : null}
          {p.workflow ? (
            <DescriptionListItem term={t.provTermWorkflow} mono>
              <MaybeLink href={p.workflow_url} mono>
                <Breakable text={p.workflow} />
              </MaybeLink>
            </DescriptionListItem>
          ) : null}
          {p.trigger ? (
            <DescriptionListItem term={t.provTermTrigger} mono>
              {p.trigger}
            </DescriptionListItem>
          ) : null}
          {runner ? (
            <DescriptionListItem term={t.provTermRunner}>
              {runner}
            </DescriptionListItem>
          ) : null}
          {runHref ? (
            <DescriptionListItem term={t.provTermRun}>
              <Link href={runHref} external>
                {t.provViewRun}
              </Link>
            </DescriptionListItem>
          ) : null}
        </>
      ),
    });
  }
  if (statement || p.signed_at || p.log_index !== undefined) {
    steps.push({
      key: "attestation",
      title: t.provGroupAttestation,
      caption: t.provStepAttestation,
      rows: (
        <>
          {statement ? (
            <DescriptionListItem term={t.provTermType}>
              {statement}
            </DescriptionListItem>
          ) : null}
          {p.signed_at ? (
            <DescriptionListItem term={t.provTermSigned}>
              <Time iso={p.signed_at} />
            </DescriptionListItem>
          ) : null}
          {p.log_index !== undefined ? (
            <DescriptionListItem term={t.provTermLog}>
              <MaybeLink href={p.log_url}>
                {t.provLogEntry(String(p.log_index))}
              </MaybeLink>
            </DescriptionListItem>
          ) : null}
        </>
      ),
    });
  }

  return (
    <Section facts id="provenance-panel" title={t.provPanel}>
      <p className="m-0 mb-4 text-small text-fg-muted">{t.provPanelIntro}</p>
      <div className="@container/prov">
        <ol className="m-0 flex list-none flex-col gap-6 p-0 @min-[640px]/prov:flex-row">
          {steps.map((step, i) => (
            <FlowStep
              key={step.key}
              title={step.title}
              caption={step.caption}
              joined={i > 0}
            >
              {step.rows}
            </FlowStep>
          ))}
        </ol>
      </div>
    </Section>
  );
}
