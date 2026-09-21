import type { ReactNode } from "react";

import type { ArtifactDetail, ArtifactSummary } from "@/lib/types";
import { Alert, AlertDescription } from "@/components/ui/alert";
import { Badge } from "@/components/ui/badge";
import { Card, CardTitle } from "@/components/ui/card";
import { NotAvailableBanner } from "@/components/not-available-banner";
import { LocalDateTime } from "@/components/local-time";
import {
  SigningKeyPanel,
  VerificationFileRow,
  VulnerabilitiesCard,
  type FileDetailsQuery,
} from "./cells";
import { GoFilesTable, MavenFilesTable, TerraformPlatformsTable, VersionSummaryCard } from "./file-tables";

// MultiFileSection is PackageDetail's shape for ecosystems that already
// cache more than one file per version under a real Version — terraform's
// per-platform archives, maven's jar/sources/javadoc/pom, go's info/mod/
// zip triple (see MULTI_FILE_ECOSYSTEMS's doc). Vulnerabilities is
// artifact.vulnerabilities' own real per-version verdict, same as every
// other shape — a multi-file table's own rows are per-platform archives
// of the SAME version, not distinct versions, so there's exactly one
// scan result to show, not one per row. Signature verification only
// exists for terraform (its own real SHASUMS+GPG check) — maven/go get
// no second card, matching "provenance-based, not ecosystem-based" for
// a proxied artifact that has nothing else to verify.
export function MultiFileSection({
  ecosystem,
  name,
  platformRows,
  terraformPlatformRows,
  terraformVerificationRows,
  multiFileDetails,
  selected,
  onSelect,
  artifact: a,
  onDownloadRow,
}: {
  ecosystem: string;
  name: string;
  platformRows: ArtifactSummary[];
  terraformPlatformRows: { row: ArtifactSummary; detail: FileDetailsQuery }[];
  terraformVerificationRows: { row: ArtifactSummary; detail: FileDetailsQuery }[];
  multiFileDetails: FileDetailsQuery[];
  selected?: { version: string; path: string };
  onSelect: (version: string, path: string) => void;
  artifact?: ArtifactDetail;
  onDownloadRow: (version: string, path: string) => void;
}) {
  const summaryItems: { label: string; value: ReactNode; mono?: boolean }[] = [
    {
      label:
        ecosystem === "terraform"
          ? "Namespace"
          : ecosystem === "go"
            ? "Module"
            : "Group : Artifact",
      value: ecosystem === "terraform" ? name.split("/")[0] : name,
      mono: ecosystem !== "terraform",
    },
    {
      label: "Files cached",
      value: ecosystem === "go" ? `${platformRows.length} of 3` : `${platformRows.length} cached`,
    },
    {
      label: "Most recently cached",
      value: platformRows.length ? (
        <LocalDateTime
          iso={platformRows.reduce((latest, r) => (r.cached_at > latest ? r.cached_at : latest), "")}
        />
      ) : (
        "–"
      ),
    },
    {
      label: "Total downloads",
      value: platformRows.reduce((sum, r) => sum + r.download_count, 0).toLocaleString(),
    },
  ];

  return (
    <div className="space-y-4">
      <VersionSummaryCard items={summaryItems} />
      <Card>
        <CardTitle className="mb-3">{ecosystem === "terraform" ? "Platforms" : "Files"}</CardTitle>
        {ecosystem === "terraform" && (
          <TerraformPlatformsTable
            rows={terraformPlatformRows.map((x) => x.row)}
            details={terraformPlatformRows.map((x) => x.detail)}
            selected={selected}
            onSelect={onSelect}
          />
        )}
        {ecosystem === "maven" && (
          <MavenFilesTable
            rows={platformRows}
            details={multiFileDetails}
            selected={selected}
            onSelect={onSelect}
          />
        )}
        {ecosystem === "go" && (
          <GoFilesTable
            rows={platformRows}
            details={multiFileDetails}
            selected={selected}
            onSelect={onSelect}
          />
        )}
      </Card>
      {a && (
        <div className={ecosystem === "terraform" ? "grid gap-4 lg:grid-cols-2" : undefined}>
          <Card>
            <CardTitle className="mb-3">Vulnerabilities</CardTitle>
            <VulnerabilitiesCard vulnerabilities={a.vulnerabilities} />
          </Card>
          {ecosystem === "terraform" && (
            <Card>
              <CardTitle className="mb-3">Signature Verification</CardTitle>
              {a.attestations.kind === "terraform_gpg_signature" ? (
                <>
                  <Alert>
                    <AlertDescription>
                      <div className="flex items-center gap-2">
                        <Badge variant="success">Verified</Badge>
                        <span className="text-text-muted">
                          {a.attestations.reason} at{" "}
                          <LocalDateTime iso={a.attestations.verified_at} />
                        </span>
                      </div>
                    </AlertDescription>
                  </Alert>
                  {a.attestations.signing_key && (
                    <SigningKeyPanel signingKey={a.attestations.signing_key} />
                  )}
                </>
              ) : (
                <NotAvailableBanner reason={a.attestations.reason} />
              )}
              {/* SHASUMS + its detached GPG signature, cached the same
                  way the provider zip is (terraformProviderVerificationFileHandler)
                  — shown for completeness once kurra has actually seen a
                  request for this version's download-metadata, same
                  "nothing to show until something's warmed the cache"
                  posture as everything else on this page. Absent (not a
                  loading state) until then. */}
              {terraformVerificationRows.length > 0 && (
                <div className="mt-3 space-y-2">
                  {terraformVerificationRows.map(({ row, detail }) => (
                    <VerificationFileRow
                      key={row.path}
                      row={row}
                      detail={detail}
                      onDownload={() => onDownloadRow(row.version, row.path)}
                    />
                  ))}
                </div>
              )}
            </Card>
          )}
        </div>
      )}
    </div>
  );
}
