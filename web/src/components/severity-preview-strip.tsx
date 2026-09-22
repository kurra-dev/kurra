import { SEVERITY_LEVELS, decisionAt, type SeverityLevel, type Decision } from "@/lib/severity";
import { cn } from "@/lib/utils";

// Same verdict-color mapping GOVERNANCE_BADGE_VARIANT already uses
// (package-detail/format.ts) — allow/quarantine/block are the one place
// this app spends color outside pure UI state.
const DECISION_CLASS: Record<Decision, string> = {
  allow: "bg-success/15 text-success",
  quarantine: "bg-warning/15 text-warning",
  block: "bg-danger/15 text-danger",
};

// SeverityPreviewStrip answers "what does this actually do right now" —
// a real finding at each of the four severities, evaluated against
// quarantineAt/blockAt exactly the way enterprise/advisoryquarantine's
// Evaluator would (see lib/severity.ts's decisionAt). Purely derived
// from its own props — no query of its own — so a caller can preview a
// not-yet-saved selection, not just the last-saved one.
export function SeverityPreviewStrip({
  quarantineAt,
  blockAt,
}: {
  quarantineAt: SeverityLevel;
  blockAt: SeverityLevel | undefined;
}) {
  return (
    <div>
      <p className="mb-1 text-[11px] text-text-faint">What this does right now</p>
      <div className="flex overflow-hidden rounded-[var(--radius)] border border-border">
        {SEVERITY_LEVELS.map((level, i) => {
          const decision = decisionAt(level, quarantineAt, blockAt);
          return (
            <div
              key={level}
              className={cn(
                "flex-1 px-1 py-1.5 text-center text-[10.5px] font-semibold",
                i > 0 && "border-l border-surface",
                DECISION_CLASS[decision],
              )}
            >
              <span className="mb-0.5 block text-[9.5px] font-medium uppercase tracking-wide opacity-75">
                {level}
              </span>
              {decision}
            </div>
          );
        })}
      </div>
    </div>
  );
}
