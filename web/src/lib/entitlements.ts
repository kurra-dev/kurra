import type { Entitlements } from "./types";

// Human-facing catalog for entitlementsResponse's feature booleans — see
// internal/entitlement.Feature's doc for what each one actually gates.
// Keyed by the same JSON field the API returns, so a feature added there
// only needs a row added here, not a new lookup mechanism. Shared
// between usage.tsx's own entitlements table and billing.tsx's plan
// feature lists — both render the exact same entitlement.Feature string
// set, just from two different response shapes (Entitlements' booleans
// vs. a plan's own feature-string array).
export const FEATURE_CATALOG: {
  key: keyof Entitlements;
  label: string;
  description: string;
}[] = [
  {
    key: "sso",
    label: "Single sign-on",
    description: "SAML/OIDC login for org members.",
  },
  {
    key: "advanced_rbac",
    label: "Advanced RBAC",
    description: "Org-level roles and per-upstream access control.",
  },
  {
    key: "custom_roles",
    label: "Custom roles",
    description: "Tenant-defined permission bundles.",
  },
  {
    key: "artifact_governance",
    label: "Artifact governance",
    description: "Manual block/quarantine overrides on packages.",
  },
  {
    key: "advisory_quarantine",
    label: "Automatic advisory quarantine",
    description: "Auto-quarantine driven by upstream advisory data.",
  },
  {
    key: "osv_proactive_sync",
    label: "Proactive vulnerability sync",
    description: "Background OSV ingestion, ahead of pull-through traffic.",
  },
  {
    key: "typosquat_detection",
    label: "Typosquat detection",
    description: "Fast-path name-abuse detection on package requests.",
  },
  {
    key: "sbom",
    label: "SBOM generation",
    description: "Automatic SBOM generation for docker/helm artifacts.",
  },
  {
    key: "private_registry",
    label: "Private registry",
    description: "Publish your own packages through kurra (npm, Helm).",
  },
  {
    key: "distributed_runtime",
    label: "Distributed rate limiting",
    description: "HA-correct rate limiting and quota tracking across replicas.",
  },
  {
    key: "private_network_allowlist",
    label: "Private network allowlist",
    description:
      "Except specific internal addresses from the default SSRF block (self-hosted only).",
  },
  {
    key: "audit_export",
    label: "Audit trail export",
    description:
      "Bulk CSV/NDJSON download of a tenant's or organization's audit trail.",
  },
];
