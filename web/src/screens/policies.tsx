import { PageHeader } from "@/components/page-header";
import { EmptyState } from "@/components/empty-state";

// Policies is CompliancePolicies.dc.html's own explicitly-not-real
// artboard (the wireframe migration tracker, page 7): an
// OPA-style policy engine doesn't exist on the backend, so this sketches
// the shape as a dashed "Roadmap" banner rather than building UI against
// nothing — EmptyState's existing dashed-border treatment already is
// that banner, reused as-is rather than inventing a second one.
export function Policies() {
  return (
    <div>
      <PageHeader
        title="Policies"
        subtitle="Custom rules for how kurra evaluates and enforces artifacts."
        level="panel"
      />
      <EmptyState
        title="Roadmap"
        description="A policy engine for writing your own allow/quarantine/denylist rules isn't built yet. This tab is a placeholder for when that becomes a real product decision."
      />
    </div>
  );
}
