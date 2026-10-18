import snapshot from "./control-coverage.gen.json";

/**
 * Which ecosystems each control covers, read from control-coverage.gen.json: the same table
 * GET /api/v1/control-coverage returns, written from the server's own by a Go test. The console is embedded in the
 * server's binary, so it is never older than the table. Nothing here lists an ecosystem by hand.
 */

export type ControlId =
  | "reputation"
  | "minimum_age"
  | "advisory"
  | "license"
  | "registry_signature"
  | "build_attestation"
  | "digest";

export type CoverageLevel = "covered" | "partial" | "not_covered";

/**
 * Whose limit it is that a control does not run: the ecosystem has no such mechanism ("ecosystem"), or it has one and
 * kurra does not use it ("kurra", a gap).
 */
export type CoverageCause = "ecosystem" | "kurra";

/**
 * What a control that runs depends on besides the ecosystem offering it: public keys the tenant registers on the registry
 * ("keys"), a public upstream registry ("public_upstream"), or the enterprise build ("enterprise").
 */
export type CoverageNeed = "keys" | "public_upstream" | "enterprise";

const NEEDS: readonly CoverageNeed[] = [
  "keys",
  "public_upstream",
  "enterprise",
];

interface Row {
  ecosystem: string;
  controls: {
    control: string;
    level: string;
    cause?: string;
    needs?: string[];
    detail?: string;
  }[];
}

const rows: Row[] = snapshot.data;

/** Every ecosystem, in the order the server lists them. */
export const COVERAGE_ECOSYSTEMS: readonly string[] = rows.map(
  (r) => r.ecosystem,
);

/** Every control, in the order the server lists them. */
export const COVERAGE_CONTROLS: readonly ControlId[] = (
  rows[0]?.controls ?? []
).map((c) => c.control as ControlId);

/** How far `control` covers `ecosystem`. An ecosystem the table does not list is not covered. */
export function coverageOf(
  ecosystem: string,
  control: ControlId,
): CoverageLevel {
  const level = rows
    .find((r) => r.ecosystem === ecosystem)
    ?.controls.find((c) => c.control === control)?.level;
  return level === "covered" || level === "partial" ? level : "not_covered";
}

/**
 * Whose limit it is that `control` does not run for `ecosystem`, or does not run everywhere in it. Set on every control
 * that is not covered; on a partly covered one when a single cause explains the part that is not; undefined otherwise.
 */
export function causeOf(
  ecosystem: string,
  control: ControlId,
): CoverageCause | undefined {
  const cause = rows
    .find((r) => r.ecosystem === ecosystem)
    ?.controls.find((c) => c.control === control)?.cause;
  return cause === "ecosystem" || cause === "kurra" ? cause : undefined;
}

/** What `control` needs before it runs for `ecosystem`, in the server's order; empty when it needs nothing, or does not run. */
export function needsOf(
  ecosystem: string,
  control: ControlId,
): readonly CoverageNeed[] {
  const needs = rows
    .find((r) => r.ecosystem === ecosystem)
    ?.controls.find((c) => c.control === control)?.needs;
  return (needs ?? []).filter((n): n is CoverageNeed =>
    NEEDS.includes(n as CoverageNeed),
  );
}

/** Every need some cell of the table lists, in a fixed order: the ones a legend has to explain. */
export const coverageNeedsShown = (): readonly CoverageNeed[] =>
  NEEDS.filter((n) =>
    COVERAGE_ECOSYSTEMS.some((e) =>
      COVERAGE_CONTROLS.some((c) => needsOf(e, c).includes(n)),
    ),
  );

/**
 * How the server says `control` covers `ecosystem`, or why it does not. English text from the server, like an API error's
 * message; "" when the control covers the whole ecosystem.
 */
export const detailOf = (ecosystem: string, control: string): string =>
  rows
    .find((r) => r.ecosystem === ecosystem)
    ?.controls.find((c) => c.control === control)?.detail ?? "";

/** The ecosystems `control` covers, wholly or in part. */
export const coveredBy = (control: ControlId): readonly string[] =>
  COVERAGE_ECOSYSTEMS.filter((e) => coverageOf(e, control) !== "not_covered");

/** The ecosystems `control` does not cover. */
export const notCoveredBy = (control: ControlId): readonly string[] =>
  COVERAGE_ECOSYSTEMS.filter((e) => coverageOf(e, control) === "not_covered");
