/**
 * The public registry each fixed-upstream ecosystem pulls from (internal/registry/<eco>/<eco>.go's defaultUpstream), shown
 * read-only under the table. npm can be pointed elsewhere by a tenant setting (npm_upstream_url), not by an upstream row.
 */
export const DEFAULT_BUILT_IN: readonly {
  ecosystem: string;
  host: string;
}[] = [
  { ecosystem: "npm", host: "registry.npmjs.org" },
  { ecosystem: "pypi", host: "pypi.org" },
  { ecosystem: "maven", host: "repo1.maven.org" },
  { ecosystem: "go", host: "proxy.golang.org" },
  { ecosystem: "cargo", host: "crates.io" },
  { ecosystem: "nuget", host: "api.nuget.org" },
  { ecosystem: "rubygems", host: "rubygems.org" },
];
