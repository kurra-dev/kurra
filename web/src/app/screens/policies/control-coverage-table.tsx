import { AnchorTarget } from "@/components/anchor-nav";
import { Icon, VerdictIcon } from "@/components/icon";
import {
  SectionHeader,
  SectionHeaderDescription,
  SectionHeaderTitle,
} from "@/components/section-header";
import { Table, type TableColumn } from "@/components/table";
import { EMPTY_VALUE } from "@/hooks";

import {
  COVERAGE_CONTROLS,
  COVERAGE_ECOSYSTEMS,
  causeOf,
  coverageNeedsShown,
  coverageOf,
  detailOf,
  needsOf,
  type ControlId,
  type CoverageCause,
  type CoverageLevel,
  type CoverageNeed,
} from "../../lib/control-coverage";
import { NEED_GLYPH } from "./coverage-need-glyph";
import type { PoliciesMessages } from "./policies.messages";

interface Row {
  id: string;
}

/** The section's heading, which the page's section list links to. */
export const COVERAGE_HEADING_ID = "policies-coverage-heading";

/**
 * A covered cell is the tick the advisories page uses for an allowed decision (the verdict glyph, not the pill: a row
 * holds one pill, and this one holds six cells). Covered in part adds "In part" beside it. What a check needs is a glyph
 * under the tick, one line each, explained in the legend under the table; not covered is the empty value, or a marked gap.
 * The words for assistive technology are always there.
 */
function Cell({
  level,
  cause,
  needs,
  t,
}: {
  level: CoverageLevel;
  cause: CoverageCause | undefined;
  needs: readonly CoverageNeed[];
  t: PoliciesMessages;
}) {
  if (level === "not_covered") {
    const words = (
      <span className="sr-only">{t.coverageNotCovered(cause)}</span>
    );
    // A gap is the ecosystem offering what kurra does not use: it is marked, where nothing to use is an empty value.
    if (cause === "kurra") {
      return (
        <span className="inline-flex items-center gap-1">
          <VerdictIcon
            verdict="quarantined"
            size={16}
            className="text-verdict-quarantine"
          />
          <span aria-hidden="true" className="text-small text-fg-muted">
            {t.coverageGap}
          </span>
          {words}
        </span>
      );
    }
    return (
      <span className="text-fg-muted">
        <span aria-hidden="true">{EMPTY_VALUE}</span>
        {words}
      </span>
    );
  }
  const words = <span className="sr-only">{t.coverageLevel(level)}</span>;
  return (
    <span className="inline-flex flex-col items-start gap-1">
      <span className="inline-flex items-center gap-1">
        <VerdictIcon
          verdict="allowed"
          size={16}
          className="text-verdict-allow"
        />
        {level === "partial" ? (
          <span aria-hidden="true" className="text-small text-fg-muted">
            {t.coverageInPart}
          </span>
        ) : null}
      </span>
      {needs.map((need) => {
        const glyph = NEED_GLYPH[need];
        return glyph ? (
          <span key={need}>
            <Icon name={glyph} size={16} className="text-fg-muted" />
            <span className="sr-only">{t.coverageNeedExplained(need)}</span>
          </span>
        ) : null;
      })}
      {words}
    </span>
  );
}

const rows: readonly Row[] = COVERAGE_ECOSYSTEMS.map((id) => ({ id }));

function columns(t: PoliciesMessages): readonly TableColumn<Row>[] {
  return [
    {
      id: "ecosystem",
      header: t.coverageEcosystem,
      identity: true,
      priority: 1,
      cell: (r) => t.ecosystemName(r.id),
    },
    ...COVERAGE_CONTROLS.map((control): TableColumn<Row> => ({
      id: control,
      header: t.coverageControl(control),
      priority: 1,
      cell: (r) => (
        <Cell
          level={coverageOf(r.id, control)}
          cause={causeOf(r.id, control)}
          needs={needsOf(r.id, control)}
          t={t}
        />
      ),
    })),
  ];
}

/**
 * The cells that cover only part of an ecosystem, and the gaps, with the server's explanation of which part, or of what
 * the ecosystem offers that kurra does not use. A cell with nothing to use is explained by its dash.
 */
function partialNotes(t: PoliciesMessages) {
  const notes: { key: string; text: string }[] = [];
  for (const eco of COVERAGE_ECOSYSTEMS) {
    for (const control of COVERAGE_CONTROLS) {
      const isGap =
        coverageOf(eco, control) === "not_covered" &&
        causeOf(eco, control) === "kurra";
      if (coverageOf(eco, control) !== "partial" && !isGap) continue;
      notes.push({
        key: `${eco}.${control}`,
        text: t.coveragePartialNote(
          t.ecosystemName(eco),
          t.coverageControl(control as ControlId),
          detailOf(eco, control),
        ),
      });
    }
  }
  return notes;
}

/**
 * Which ecosystems each control covers, for every ecosystem: the table behind the rows above, so a setting that does
 * nothing for an ecosystem is explained. Read-only, from the server's coverage table.
 */
export function ControlCoverageTable({ t }: { t: PoliciesMessages }) {
  const notes = partialNotes(t);
  // Only the needs some cell shows are explained: a need the table never lists has nothing to explain.
  const needs = coverageNeedsShown();
  return (
    <section aria-labelledby={COVERAGE_HEADING_ID} className="grid gap-3">
      <SectionHeader>
        <SectionHeaderTitle asChild>
          <AnchorTarget id={COVERAGE_HEADING_ID}>
            {t.coverageHeading}
          </AnchorTarget>
        </SectionHeaderTitle>
        <SectionHeaderDescription>
          {t.coverageDescription}
        </SectionHeaderDescription>
      </SectionHeader>
      <Table<Row>
        stickyHeader={false}
        caption={t.coverageTableName}
        columns={columns(t)}
        rows={rows}
        getRowLabel={(r) => t.ecosystemName(r.id)}
      />
      {needs.length > 0 ? (
        <ul className="text-small text-fg-muted grid list-none gap-1 ps-0">
          {needs.map((need) => {
            const glyph = NEED_GLYPH[need];
            return glyph ? (
              <li key={need} className="flex items-center gap-2">
                <Icon name={glyph} size={16} />
                <span>{t.coverageNeedExplained(need)}</span>
              </li>
            ) : null;
          })}
        </ul>
      ) : null}
      {notes.length > 0 ? (
        <ul className="text-small text-fg-muted grid gap-1">
          {notes.map((n) => (
            <li key={n.key}>{n.text}</li>
          ))}
        </ul>
      ) : null}
    </section>
  );
}
