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

interface Row {
  ecosystem: string;
  controls: { control: string; level: string; detail?: string }[];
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
