import { useId, type ReactNode } from "react";

import { CodeBlock } from "@/components/code-block";
import {
  DescriptionList,
  DescriptionListItem,
} from "@/components/description-list";
import { InlineAlert } from "@/components/inline-alert";
import { Link } from "@/components/link";
import { Table, type TableColumn } from "@/components/table";
import { EMPTY_VALUE } from "@/hooks";

import type { OCIBuildMaterial } from "../../lib/types-package-detail";
import {
  buildInfoStatus,
  materialRole,
  pickBuildInfo,
  shortDigest,
  shortRevision,
  type MaterialRole,
} from "./build-info-facts";
import {
  usePackageDetailMessages,
  type PackageDetailMessages,
} from "./package-detail.messages";
import { Section, Unavailable } from "./parts";
import {
  bareUrl,
  httpsHref,
  provenanceOf,
  statementOf,
} from "./provenance-facts";
import type { PackageDetailModel } from "./use-package-detail";

/** A value, linked when it is an https URL. */
function SourceLink({ url }: { url: string }) {
  const href = httpsHref(url);
  return href ? (
    <Link href={href} external mono>
      {bareUrl(href)}
    </Link>
  ) : (
    <>{url}</>
  );
}

interface MaterialRow {
  id: string;
  material: OCIBuildMaterial;
  role: MaterialRole | undefined;
}

function roleName(role: MaterialRole | undefined, t: PackageDetailMessages) {
  switch (role) {
    case "base":
      return t.buildInfoRoleBase;
    case "frontend":
      return t.buildInfoFrontend;
    case "source":
      return t.buildInfoRoleSource;
    default:
      return undefined;
  }
}

function materialColumns(
  t: PackageDetailMessages,
): readonly TableColumn<MaterialRow>[] {
  return [
    {
      id: "input",
      header: t.colBuildInput,
      identity: true,
      priority: 1,
      mono: true,
      sortable: true,
      sortValue: (r) => r.material.ref,
      cell: (r) =>
        r.role === "source" && httpsHref(r.material.ref) ? (
          <SourceLink url={r.material.ref} />
        ) : (
          r.material.ref
        ),
    },
    {
      id: "role",
      header: t.colBuildRole,
      priority: 1,
      width: 160,
      sortable: true,
      sortValue: (r) => roleName(r.role, t) ?? null,
      cell: (r) => roleName(r.role, t) ?? EMPTY_VALUE,
    },
    {
      id: "platform",
      header: t.colPlatform,
      priority: 3,
      width: 128,
      mono: true,
      sortable: true,
      sortValue: (r) => r.material.platform ?? null,
      cell: (r) => r.material.platform ?? EMPTY_VALUE,
    },
    {
      id: "digest",
      header: t.colBuildDigest,
      priority: 2,
      width: 200,
      mono: true,
      truncate: "middle",
      sortable: true,
      sortValue: (r) => r.material.digest ?? null,
      cell: (r) => r.material.digest ?? EMPTY_VALUE,
    },
  ];
}

/** One titled part of the panel: a heading, a line saying what it shows, then the content. */
function SubSection({
  title,
  help,
  children,
}: {
  title: string;
  help: string;
  children: ReactNode;
}) {
  const headingId = useId();
  return (
    <section className="flex flex-col gap-2" aria-labelledby={headingId}>
      <div className="flex flex-col gap-0.5">
        <h4 id={headingId} className="m-0 text-body-strong text-fg-default">
          {title}
        </h4>
        <p className="m-0 text-small text-fg-muted">{help}</p>
      </div>
      {children}
    </section>
  );
}

/** The images and repositories the build used, with what each was to it when that is known. */
function MaterialsTable({
  materials,
  baseDigest,
}: {
  materials: readonly OCIBuildMaterial[];
  baseDigest: string | undefined;
}) {
  const t = usePackageDetailMessages();
  const rows: MaterialRow[] = materials.map((material, i) => ({
    id: `material-${i}`,
    material,
    role: materialRole(material, baseDigest),
  }));
  return (
    <SubSection title={t.buildInfoMaterials} help={t.buildInfoMaterialsHelp}>
      <Table<MaterialRow>
        stickyHeader={false}
        clientSort
        caption={t.buildInfoMaterials}
        columns={materialColumns(t)}
        rows={rows}
        getRowLabel={(r) => r.material.ref}
      />
    </SubSection>
  );
}

/**
 * What a Docker image's build says about itself, for the platform the page shows: the base image its annotations
 * name, and what its BuildKit provenance says (source, builder, the images pulled into the build, the Dockerfile).
 * The upstream reports all of it and Kurra verifies none of it, which the description says. Absent for an image no
 * Docker mirror recorded.
 */
export function BuildInfoSection({ m }: { m: PackageDetailModel }) {
  const t = usePackageDetailMessages();
  const q = m.buildInfo;
  const b = pickBuildInfo(q.data?.data ?? []);
  if (!q.isLoading && !b) return null;

  const platform = m.isImageIndex
    ? m.platforms.find((p) => p.digest === m.platformDigest)?.platform
    : undefined;
  // Nothing signs BuildKit provenance or annotations: the description says what was checked and what cannot be.
  const description = b
    ? [
        b.attestation
          ? t.buildInfoReportedBy(b.reported_by)
          : t.buildInfoReportedByAnnotations(b.reported_by),
        platform ? t.buildInfoForPlatform(platform) : "",
      ]
        .filter(Boolean)
        .join(" ")
    : undefined;
  const a = b?.attestation;
  const ann = b?.annotations;
  const status = b ? buildInfoStatus(b, t) : undefined;
  const statement = statementOf(a?.predicate_type);
  const source = a?.source_repository ?? ann?.source;
  const revision = a?.source_ref ?? ann?.revision;
  // Provenance its publisher signed (a keyless cosign signature or SLSA provenance) is verified, and has a panel.
  const signed = m.artifact.data ? provenanceOf(m.artifact.data) : undefined;

  return (
    <Section
      title={t.buildInfoPanel}
      description={description}
      status={q.isLoading ? "loading" : "ready"}
    >
      {b ? (
        <div className="flex flex-col gap-4">
          {signed ? (
            <InlineAlert tone="success">
              {t.buildInfoSignedProvenance}{" "}
              <Link href="#provenance-panel">{t.buildInfoSeeProvenance}</Link>
            </InlineAlert>
          ) : null}
          {status ? <Unavailable>{status}</Unavailable> : null}
          {a && !a.subject_matches ? (
            <InlineAlert tone="warning">
              {t.buildInfoSubjectMismatch}
            </InlineAlert>
          ) : null}
          <DescriptionList>
            {ann?.base_name ? (
              <DescriptionListItem term={t.buildInfoBaseImage} mono>
                {ann.base_name}
                {ann.base_digest ? (
                  <span className="text-fg-muted" title={ann.base_digest}>
                    {" "}
                    {shortDigest(ann.base_digest)}
                  </span>
                ) : null}
              </DescriptionListItem>
            ) : null}
            {source ? (
              <DescriptionListItem term={t.buildInfoSource}>
                <SourceLink url={source} />
              </DescriptionListItem>
            ) : null}
            {revision ? (
              <DescriptionListItem term={t.buildInfoRevision} mono>
                <span title={revision}>{shortRevision(revision)}</span>
              </DescriptionListItem>
            ) : null}
            {a?.source_path ? (
              <DescriptionListItem term={t.buildInfoDockerfilePath} mono>
                {a.source_path}
              </DescriptionListItem>
            ) : null}
            {a?.builder_id ? (
              <DescriptionListItem term={t.buildInfoBuilder}>
                <SourceLink url={a.builder_id} />
              </DescriptionListItem>
            ) : null}
            {statement?.kind === "slsa" ? (
              <DescriptionListItem term={t.buildInfoStatement}>
                {t.provStatementSlsa(statement.version)}
              </DescriptionListItem>
            ) : null}
          </DescriptionList>
          {a && a.materials.length > 0 ? (
            <MaterialsTable
              materials={a.materials}
              baseDigest={ann?.base_digest}
            />
          ) : null}
          {a ? (
            <SubSection
              title={t.buildInfoDockerfile}
              help={t.buildInfoDockerfileHelp}
            >
              {a.dockerfile ? (
                <>
                  <CodeBlock
                    label={a.source_path || t.buildInfoDockerfile}
                    code={a.dockerfile}
                    language="docker"
                    lineNumbers="on"
                  />
                  {a.dockerfile_truncated ? (
                    <p className="m-0 text-small text-fg-muted">
                      {t.buildInfoDockerfileTruncated}
                    </p>
                  ) : null}
                </>
              ) : (
                <Unavailable>{t.buildInfoNoDockerfile}</Unavailable>
              )}
            </SubSection>
          ) : null}
        </div>
      ) : null}
    </Section>
  );
}
