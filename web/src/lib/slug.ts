// Mirrors internal/githubauth.deriveTenantSlug exactly — same collision
// posture: tenants.slug is unique only among live rows, and
// tenancy.Store doesn't translate a unique-violation into a retryable
// sentinel error, so a random suffix (always, not just on collision)
// keeps that astronomically unlikely without adding that plumbing here.
// Used by CreateTenant.dc.html's name-only form, which deliberately
// doesn't ask the operator for a slug at all.
export function deriveSlug(name: string): string {
  let slug = name
    .toLowerCase()
    .replace(/[^a-z0-9]+/g, "-")
    .replace(/^-+|-+$/g, "");
  if (!slug) slug = "tenant";
  if (slug.length > 40) slug = slug.slice(0, 40);
  return `${slug}-${randomSlugSuffix()}`;
}

function randomSlugSuffix(): string {
  const bytes = new Uint8Array(4);
  crypto.getRandomValues(bytes);
  return Array.from(bytes, (b) => b.toString(16).padStart(2, "0")).join("");
}
