// The four settings keys internal/tenancy.EffectiveSettings gives floor
// (not flat-override) merge semantics to — see its own doc comment.
// Shared by AdvisoryQuarantineSection (tenant view, reads these plus
// the sibling enabled/first-pull/fail-closed keys) and
// OrgVulnerabilityFloorSection (org view, writes only these four) so
// the two can't drift out of sync on the literal key names.
export const NPM_ADVISORY_QUARANTINE_SEVERITY_KEY = "npm_advisory_quarantine_severity";
export const NPM_ADVISORY_BLOCK_SEVERITY_KEY = "npm_advisory_block_severity";
export const OSV_QUARANTINE_SEVERITY_KEY = "osv_quarantine_severity";
export const OSV_BLOCK_SEVERITY_KEY = "osv_block_severity";
