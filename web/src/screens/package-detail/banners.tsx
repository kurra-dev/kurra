import { AlertTriangle } from "lucide-react";

import { Alert, AlertDescription } from "@/components/ui/alert";

// HelmMechanicsBanner explains, once per Helm package page, that this
// is internal/api/oci.go's own Docker/OCI handlers under an
// ecosystem:"helm" label (docs/helm/README.md) — same digest-addressed
// manifest/blob caching, no separate Helm code path. See
// PackageDetailHelm.dc.html's identical intro card.
export function HelmMechanicsBanner() {
  return (
    <Alert className="mb-4">
      <AlertDescription>
        <b className="text-text">Mechanically identical to Docker/OCI.</b> A Helm mirror is{" "}
        <code className="rounded-[var(--radius)] bg-surface-alt px-1 py-0.5 font-mono text-xs">
          internal/api/oci.go
        </code>
        &apos;s own handlers under an <code className="rounded-[var(--radius)] bg-surface-alt px-1 py-0.5 font-mono text-xs">ecosystem:&quot;helm&quot;</code>{" "}
        label — same digest-addressed manifest/blob caching, no per-layer
        history (a chart has exactly one content layer, the{" "}
        <code className="rounded-[var(--radius)] bg-surface-alt px-1 py-0.5 font-mono text-xs">.tgz</code>). Chart.yaml-derived
        fields (app version, description, maintainers, dependencies) are parsed straight off the
        config layer below the first time kurra downloads it — see Chart metadata.
      </AlertDescription>
    </Alert>
  );
}

// GroupingGapBanner flags the PyPI Files table as a client-side
// reconstruction, not real upstream grouping — see parsePyPIFilename's
// doc for the underlying gap (internal/api/pypi.go never sets Version).
export function GroupingGapBanner() {
  return (
    <Alert variant="destructive" className="mb-4">
      <AlertTriangle aria-hidden="true" />
      <AlertDescription>
        <b className="text-danger">This isn't a missing layout, it's a broken one.</b> kurra's PyPI
        adapter never sets a real version on a cached file — every file is grouped by its own cache
        path instead. The table below reconstructs version groups by parsing filenames client-side;
        the real fix is teaching the adapter to set a version, which isn't done yet.
      </AlertDescription>
    </Alert>
  );
}
