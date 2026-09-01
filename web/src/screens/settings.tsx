import { useEffect, useState } from "react";
import { toast } from "sonner";

import { useAuth } from "@/lib/auth";
import {
  useTenantSettings,
  usePutTenantSettings,
} from "@/lib/queries/settings";
import { APIError } from "@/lib/api";
import { PageHeader } from "@/components/page-header";
import { Button } from "@/components/ui/button";
import { Label } from "@/components/ui/label";
import { Skeleton } from "@/components/ui/skeleton";
import { Alert, AlertDescription } from "@/components/ui/alert";

// A raw JSON editor, not a fixed form — tenancy.EffectiveSettings is a
// genuinely freeform map[string]any (see the architecture doc's
// "Extending kurra" pattern for new settings keys), so a fixed set of
// fields here would either lag behind what the backend actually accepts
// or invent structure the API doesn't have.
export function Settings() {
  const { me } = useAuth();
  const settings = useTenantSettings(me.tenant.id);
  const putSettings = usePutTenantSettings(me.tenant.id);
  const [text, setText] = useState("");
  const [error, setError] = useState<string | null>(null);

  useEffect(() => {
    if (settings.data) setText(JSON.stringify(settings.data, null, 2));
  }, [settings.data]);

  function handleSubmit(e: React.FormEvent) {
    e.preventDefault();
    setError(null);
    let parsed: Record<string, unknown>;
    try {
      parsed = JSON.parse(text || "{}");
    } catch {
      setError("That's not valid JSON.");
      return;
    }
    putSettings.mutate(parsed, {
      onSuccess: () => toast.success("Settings saved"),
      onError: (err) =>
        setError(
          err instanceof APIError ? err.message : "Couldn't save settings.",
        ),
    });
  }

  return (
    <div>
      <PageHeader
        title="Settings"
        subtitle="Effective settings — this tenant's own values, with the organization's winning on conflict."
      />

      {settings.isLoading ? (
        <Skeleton className="h-64 w-full max-w-2xl" />
      ) : (
        <form
          onSubmit={handleSubmit}
          className="max-w-2xl space-y-3"
          noValidate
        >
          {error && (
            <Alert variant="destructive">
              <AlertDescription role="alert">{error}</AlertDescription>
            </Alert>
          )}
          <Label htmlFor="settings-json">Settings (JSON)</Label>
          <textarea
            id="settings-json"
            value={text}
            onChange={(e) => setText(e.target.value)}
            rows={16}
            spellCheck={false}
            className="w-full rounded-[var(--radius)] border border-border-strong bg-surface p-3 font-mono text-xs text-text focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-accent"
          />
          <Button type="submit" disabled={putSettings.isPending}>
            {putSettings.isPending ? "Saving…" : "Save settings"}
          </Button>
        </form>
      )}
    </div>
  );
}
