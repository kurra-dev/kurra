import { EcosystemTile } from "@/components/ecosystem-tile";
import { Table, type TableColumn } from "@/components/table";
import { EMPTY_VALUE } from "@/hooks";

import type { UpstreamCredential } from "../../lib/types-upstreams";
import { ecosystemName, tileProps } from "../package-detail/ecosystem";
import { credentialLabel } from "./upstreams-model";
import { upstreamsMessages as t } from "./upstreams.messages";

export interface BuiltInRow {
  id: string;
  ecosystem: string;
  host: string;
}

/** The fixed public registries: read-only, with the credential the tenant has set for each (one per ecosystem). */
export function BuiltInRegistries({
  rows,
  credentials,
}: {
  rows: readonly BuiltInRow[];
  /** By ecosystem; undefined when the person cannot read credentials. */
  credentials: ReadonlyMap<string, UpstreamCredential> | undefined;
}) {
  const columns: readonly TableColumn<BuiltInRow>[] = [
    {
      id: "ecosystem",
      header: t.colEcosystem,
      priority: 1,
      identity: true,
      minWidth: 150,
      cell: (r) => (
        <EcosystemTile {...tileProps(r.ecosystem)} variant="named" size="sm" />
      ),
    },
    {
      id: "registry",
      header: t.colRegistry,
      priority: 1,
      mono: true,
      minWidth: 200,
      cell: (r) => r.host,
    },
    {
      id: "credential",
      header: t.colCredential,
      priority: 2,
      minWidth: 150,
      cell: (r) => {
        if (!credentials)
          return (
            <span className="text-fg-subtle">
              {EMPTY_VALUE}
              <span className="sr-only">{t.credentialHidden}</span>
            </span>
          );
        const c = credentials.get(r.ecosystem);
        return c ? (
          credentialLabel(c)
        ) : (
          <span className="text-fg-muted">{t.credentialNone}</span>
        );
      },
    },
  ];
  if (rows.length === 0) return null;
  return (
    <section
      data-slot="built-in-registries"
      aria-labelledby="built-in-title"
      className="grid gap-2"
    >
      <h2 id="built-in-title" className="m-0 text-body-strong text-fg-default">
        {t.builtInTitle}
      </h2>
      <p className="m-0 text-small text-fg-muted">
        {t.builtInDescription}
        {rows.some((r) => r.ecosystem === "npm") ? ` ${t.builtInNpmNote}` : ""}
      </p>
      <Table
        variant="registry"
        aria-label={t.builtInTableLabel}
        columns={columns}
        rows={rows}
        getRowLabel={(r) => t.builtInLabel(ecosystemName(r.ecosystem))}
        scroll="self"
        className="isolate"
        virtualize={false}
      />
    </section>
  );
}
