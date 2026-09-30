// PLACEHOLDER. The package detail agent replaces this file; keep the exported name and props type.
// Contract: screens/package-browser/README.md ("The detail seam").

export interface PackageDetailPaneProps {
  /** Server ecosystem id (npm, pypi, docker, ...). */
  ecosystem: string;
  /** Package name; may contain "/" (scoped npm names, Maven coordinates). */
  name: string;
  /** Selected version, when the URL carries one. */
  version?: string;
  /** Selected artifact path within the version (may be empty). */
  path?: string;
  /** The user picked another version: call it and the route replaces the URL (no history entry). */
  onVersionChange?: (version: string, path: string) => void;
}

const messages = {
  title: "Package detail is not built yet",
  ecosystem: "Ecosystem",
  name: "Name",
  version: "Version",
  path: "Path",
  none: "none",
} as const;

export function PackageDetailPane({
  ecosystem,
  name,
  version,
  path,
}: PackageDetailPaneProps) {
  return (
    <div data-slot="package-detail-placeholder" className="flex flex-col gap-3">
      <h2 className="text-section text-fg-default">{messages.title}</h2>
      <dl className="grid grid-cols-[max-content_1fr] gap-x-4 gap-y-1 text-body">
        <dt className="text-fg-muted">{messages.ecosystem}</dt>
        <dd data-testid="detail-ecosystem">{ecosystem}</dd>
        <dt className="text-fg-muted">{messages.name}</dt>
        <dd data-testid="detail-name" className="text-mono">
          {name}
        </dd>
        <dt className="text-fg-muted">{messages.version}</dt>
        <dd data-testid="detail-version">{version ?? messages.none}</dd>
        <dt className="text-fg-muted">{messages.path}</dt>
        <dd data-testid="detail-path">{path ?? messages.none}</dd>
      </dl>
    </div>
  );
}
