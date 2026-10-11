import { useEffect, useState } from "react";
import { Trans } from "@lingui/react/macro";

import { Badge } from "@/components/badge";
import { Button } from "@/components/button";
import {
  DescriptionList,
  DescriptionListItem,
} from "@/components/description-list";
import { Link } from "@/components/link";
import { usePaginationMessages } from "@/components/pagination";
import { SeverityPill } from "@/components/severity-pill";
import { EMPTY_VALUE } from "@/hooks";

import type {
  AdvisoryDetail,
  ArtifactDetail,
  ArtifactSummary,
  SigningKey,
  VulnerabilityStatus,
} from "../../lib/types-package-detail";
import { ADVISORIES_PER_PAGE, REVEAL_EVENT } from "./advisory-reveal";
import type { FileDetailsQuery } from "./files-tables";
import { isSafeHttpUrl, lastPathSegment } from "./format";
import { usePackageDetailMessages } from "./package-detail.messages";
import {
  DateOnly,
  HashItem,
  RowDownloadButton,
  Section,
  Time,
  Unavailable,
} from "./parts";

/**
 * artifact.vulnerabilities: advisories (npm's own system; cargo, go, maven and nuget through the OSV engine once
 * synced; not_available or not_checked elsewhere, honestly). Each advisory carries an `advisory-<id>` anchor so the
 * advisory check row can point at it. The server's own reason text is English and internal, so the panel says what
 * is known from the status instead.
 */
export function VulnerabilitiesSection({
  vulnerabilities: v,
}: {
  vulnerabilities: VulnerabilityStatus;
}) {
  const t = usePackageDetailMessages();
  if (v.status !== "checked") {
    return (
      <Section title={t.advisoriesPanel}>
        <Unavailable>
          {v.status === "not_checked"
            ? t.advisoriesNotChecked
            : t.advisoriesNotAvailable}
        </Unavailable>
      </Section>
    );
  }
  const advisories = v.advisories ?? [];
  if (advisories.length === 0) {
    return (
      <Section title={t.advisoriesPanel}>
        <p className="m-0 flex flex-wrap items-center gap-2 text-body text-fg-muted">
          <Badge>{t.advisoriesNone}</Badge>
          <span>
            <Trans
              id="package-detail.advisories.none-as-of"
              comment="Says no advisory is known for this version, and when that was last checked. The placeholder is a relative time, for example 5 minutes ago."
            >
              No known advisories as of <Time iso={v.checked_at} />.
            </Trans>
          </span>
        </p>
      </Section>
    );
  }
  return (
    <Section title={t.advisoriesPanel} count={advisories.length}>
      <AdvisoryList advisories={advisories} />
      <p className="m-0 mt-3 text-small text-fg-muted">
        <Trans
          id="package-detail.advisories.last-checked"
          comment="Says when advisories were last checked for this version. The placeholder is a relative time, for example 5 minutes ago."
        >
          Last checked <Time iso={v.checked_at} />.
        </Trans>
      </p>
    </Section>
  );
}

function AdvisoryList({
  advisories,
}: {
  advisories: readonly AdvisoryDetail[];
}) {
  const t = usePackageDetailMessages();
  const p = usePaginationMessages();
  const [view, setView] = useState({ page: 0, reveal: "", tick: 0 });
  const pages = Math.max(1, Math.ceil(advisories.length / ADVISORIES_PER_PAGE));
  const page = Math.min(view.page, pages - 1);
  const from = page * ADVISORIES_PER_PAGE;
  const shown = advisories.slice(from, from + ADVISORIES_PER_PAGE);

  useEffect(() => {
    const on = (e: Event) => {
      const id = (e as CustomEvent<string>).detail;
      const at = advisories.findIndex((a) => a.id === id);
      if (at < 0) return;
      setView((v) => ({
        page: Math.floor(at / ADVISORIES_PER_PAGE),
        reveal: id,
        tick: v.tick + 1,
      }));
    };
    window.addEventListener(REVEAL_EVENT, on);
    return () => window.removeEventListener(REVEAL_EVENT, on);
  }, [advisories]);

  // After the revealed advisory's page has rendered.
  useEffect(() => {
    if (!view.reveal) return;
    document
      .getElementById(`advisory-${view.reveal}`)
      ?.scrollIntoView({ block: "start" });
  }, [view.tick, view.reveal]);

  const go = (next: number) =>
    setView((v) => ({ ...v, page: next, reveal: "" }));
  return (
    <>
      <ul className="m-0 list-none p-0 flex flex-col divide-y divide-border-default">
        {shown.map((a) => (
          <li
            key={a.id}
            id={`advisory-${a.id}`}
            className="flex flex-wrap items-center gap-x-3 gap-y-1 py-2 first:pt-0 last:pb-0"
          >
            <SeverityPill severity={a.severity} />
            <span className="min-w-0 flex-1 text-body">{a.title}</span>
            {a.url && isSafeHttpUrl(a.url) ? (
              <Link
                href={a.url}
                external
                aria-label={t.viewAdvisoryName(a.title)}
              >
                {t.viewAdvisory}
              </Link>
            ) : null}
          </li>
        ))}
      </ul>
      {advisories.length > ADVISORIES_PER_PAGE ? (
        <nav
          aria-label={p.navLabel}
          data-slot="advisories-pagination"
          className="mt-3 flex flex-wrap items-center justify-between gap-2 border-t border-border-default pt-3"
        >
          <span aria-live="polite" className="text-small text-fg-muted">
            {p.rangeWithTotal(from + 1, from + shown.length, advisories.length)}
          </span>
          <span className="flex items-center gap-2">
            <Button
              aria-label={p.previousName}
              disabled={page === 0}
              onClick={() => go(page - 1)}
            >
              {p.previousLabel}
            </Button>
            <Button
              aria-label={p.nextName}
              disabled={page === pages - 1}
              onClick={() => go(page + 1)}
            >
              {p.nextLabel}
            </Button>
          </span>
        </nav>
      ) : null}
    </>
  );
}

function SigningKeyDetails({ signingKey: k }: { signingKey: SigningKey }) {
  const t = usePackageDetailMessages();
  return (
    <DescriptionList>
      {k.name ? (
        <DescriptionListItem term={t.sigKeyName}>{k.name}</DescriptionListItem>
      ) : null}
      {k.email ? (
        <DescriptionListItem term={t.sigKeyEmail}>
          {k.email}
        </DescriptionListItem>
      ) : null}
      <DescriptionListItem term={t.sigKeyId} mono>
        {k.key_id}
      </DescriptionListItem>
      <HashItem
        term={t.sigKeyFingerprint}
        value={k.fingerprint}
        noun={t.sigKeyFingerprintNoun}
      />
      <DescriptionListItem term={t.sigKeyCreated}>
        <DateOnly iso={k.created_at} />
      </DescriptionListItem>
      <DescriptionListItem term={t.sigKeyExpires}>
        {k.expires_at ? <DateOnly iso={k.expires_at} /> : t.sigNever}
      </DescriptionListItem>
    </DescriptionList>
  );
}

/**
 * "Signature verification", not "Attestations". kurra never signs: it verifies. Only a Terraform provider archive
 * has a real check (SHASUMS plus GPG). The cached SHASUMS and signature files are listed with their own checksums
 * and a download.
 */
export function SignatureSection({
  artifact: a,
  ecosystem,
  verificationRows,
  onDownloadRow,
}: {
  artifact: ArtifactDetail;
  ecosystem: string;
  verificationRows?: { row: ArtifactSummary; detail: FileDetailsQuery }[];
  onDownloadRow?: (version: string, path: string) => void;
}) {
  const t = usePackageDetailMessages();
  const att = a.attestations;
  const real =
    ecosystem === "terraform" && att.kind === "terraform_gpg_signature";
  // Nothing to verify: the Trust card carries a single muted row instead of a card of its own.
  if (!real && !(verificationRows && verificationRows.length > 0)) return null;
  return (
    <Section title={t.sigPanel}>
      {real && att.kind === "terraform_gpg_signature" ? (
        <div className="flex flex-col gap-3">
          <p className="m-0 flex flex-wrap items-center gap-2 text-body text-fg-muted">
            <Badge>{t.verified}</Badge>
            <span>
              <Trans
                id="package-detail.signature.verified-at"
                comment="Says the GPG signature of the SHA256SUMS file was verified, and when. SHA256SUMS is a file name. The placeholder is a relative time, for example 5 minutes ago."
              >
                The GPG signature of the SHA256SUMS file was verified{" "}
                <Time iso={att.verified_at} />.
              </Trans>
            </span>
          </p>
          {att.signing_key ? (
            <SigningKeyDetails signingKey={att.signing_key} />
          ) : null}
        </div>
      ) : null}
      {verificationRows && verificationRows.length > 0 ? (
        <ul
          aria-label={t.sigFiles}
          className="m-0 list-none p-0 mt-3 flex flex-col divide-y divide-border-default"
        >
          {verificationRows.map(({ row, detail }) => (
            <li
              key={row.path}
              className="flex flex-wrap items-center justify-between gap-2 py-2 first:pt-0 last:pb-0"
            >
              <div className="min-w-0">
                <div className="text-small text-fg-muted">
                  {lastPathSegment(row.path)}
                </div>
                <div className="text-mono-small break-all">
                  {detail.isLoading
                    ? t.loadingCell
                    : (detail.data?.checksums.sha256 ?? EMPTY_VALUE)}
                </div>
              </div>
              <RowDownloadButton
                file={lastPathSegment(row.path)}
                onClick={() => onDownloadRow?.(row.version, row.path)}
              />
            </li>
          ))}
        </ul>
      ) : null}
    </Section>
  );
}
