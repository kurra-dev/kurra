import { APP_BASE } from "../../lib/paths";
import type { ArtifactUpstream } from "../../lib/types-package-detail";

/**
 * This app's Registry > Mirrors page; a mirror's own link opens its drawer over the list (`?mirror=<id>`). A custom upstream is
 * a mirror registry: the artifact's `upstream.id` is its registry id (internal/api/artifact_upstream.go).
 */
export const MIRRORS_URL = `${APP_BASE}/registry/mirrors`;

const DOCKER_HUB_HOST = "registry-1.docker.io";
const PACKAGIST_HOST = "repo.packagist.org";

// Keep "@" (scoped npm) and "/" (path structure); encode everything else per segment.
const path = (name: string) =>
  name
    .split("/")
    .map((s) => encodeURIComponent(s).replace(/^%40/, "@"))
    .join("/");

/**
 * The package's page on the public registry it was proxied from, or undefined: unknown ecosystem, a custom upstream
 * (there is no public page), or a name the registry's URL scheme cannot express. A missing `upstream` (an older
 * server) also yields no link, since the source is then not known to be the public one.
 */
export function sourcePackageUrl(
  ecosystem: string,
  name: string,
  upstream: ArtifactUpstream | undefined,
  version?: string,
): string | undefined {
  if (!upstream?.well_known || !name) return undefined;
  switch (ecosystem) {
    case "npm":
      return version
        ? `https://www.npmjs.com/package/${path(name)}/v/${encodeURIComponent(version)}`
        : `https://www.npmjs.com/package/${path(name)}`;
    case "pypi":
      return version
        ? `https://pypi.org/project/${encodeURIComponent(name)}/${encodeURIComponent(version)}/`
        : `https://pypi.org/project/${encodeURIComponent(name)}/`;
    case "maven": {
      const [group, artifact, ...rest] = name.split(":");
      if (!group || !artifact || rest.length > 0) return undefined;
      const base = `https://central.sonatype.com/artifact/${encodeURIComponent(group)}/${encodeURIComponent(artifact)}`;
      return version ? `${base}/${encodeURIComponent(version)}` : base;
    }
    case "cargo":
      return version
        ? `https://crates.io/crates/${encodeURIComponent(name)}/${encodeURIComponent(version)}`
        : `https://crates.io/crates/${encodeURIComponent(name)}`;
    case "nuget":
      return version
        ? `https://www.nuget.org/packages/${encodeURIComponent(name)}/${encodeURIComponent(version)}`
        : `https://www.nuget.org/packages/${encodeURIComponent(name)}`;
    case "go":
      return version
        ? `https://pkg.go.dev/${path(name)}@${encodeURIComponent(version)}`
        : `https://pkg.go.dev/${path(name)}`;
    case "rubygems":
      return version
        ? `https://rubygems.org/gems/${encodeURIComponent(name)}/versions/${encodeURIComponent(version)}`
        : `https://rubygems.org/gems/${encodeURIComponent(name)}`;
    case "terraform": {
      // Stored as "providers/<namespace>/<type>"; accept the bare "<namespace>/<type>" too.
      const parts = name.replace(/^providers\//, "").split("/");
      if (parts.length !== 2 || !parts[0] || !parts[1]) return undefined;
      const base = `https://registry.terraform.io/providers/${path(parts.join("/"))}`;
      return version ? `${base}/${encodeURIComponent(version)}` : base;
    }
    case "docker": {
      if (upstream.host !== DOCKER_HUB_HOST) return undefined;
      return name.includes("/")
        ? `https://hub.docker.com/r/${path(name)}`
        : `https://hub.docker.com/_/${encodeURIComponent(name)}`;
    }
    case "composer":
      return upstream.host === PACKAGIST_HOST
        ? `https://packagist.org/packages/${path(name)}`
        : undefined;
    default:
      return undefined;
  }
}

/**
 * The mirror's page: any upstream that carries a registry id (a custom mirror, and a mirror that points at a public host the
 * server recognises, which is reported as well-known but keeps its id). The built-in public registries of the fixed ecosystems
 * have no id and no mirror to open.
 */
export function upstreamConfigUrl(
  upstream: ArtifactUpstream | undefined,
): string | undefined {
  if (!upstream?.id) return undefined;
  return `${MIRRORS_URL}?mirror=${encodeURIComponent(upstream.id)}`;
}

/** "npm Registry (registry.npmjs.org)"; the host is dropped when it just repeats the name. */
export function upstreamLabel(upstream: ArtifactUpstream): string {
  return upstream.host && upstream.host !== upstream.name
    ? `${upstream.name} (${upstream.host})`
    : upstream.name;
}
