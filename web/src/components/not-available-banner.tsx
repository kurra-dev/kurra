import { Alert, AlertDescription } from "@/components/ui/alert";

// Renders the api.notAvailable shape (types.ts) — CVE scanning and
// attestation verification have no backend yet (the product scope doc Phase
// 2/3). Deliberately not ProposedBanner: that component's "Preview
// only." copy describes a design-stage mockup ahead of its API: this is
// a real, permanent product surface honestly reporting a gap, not a
// stand-in for one.
export function NotAvailableBanner({ reason }: { reason: string }) {
  return (
    <Alert>
      <AlertDescription>
        <b className="text-text">Not yet available.</b> {reason}
      </AlertDescription>
    </Alert>
  );
}
