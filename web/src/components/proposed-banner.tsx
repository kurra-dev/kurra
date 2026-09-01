import { Alert, AlertDescription } from "@/components/ui/alert";

// Marks a screen as a design proposal with no real backend behind it
// yet — the wireframes' own convention (a "Design note" callout) for a
// screen that's ahead of the API, not something to quietly pretend is
// real. See the functional design §3.7 / §5.2 and the frontend
// implementation plan's scope notes.
export function ProposedBanner({ children }: { children: React.ReactNode }) {
  return (
    <Alert className="mb-5">
      <AlertDescription>
        <b className="text-text">Preview only.</b> {children}
      </AlertDescription>
    </Alert>
  );
}
