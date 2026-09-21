import { useEffect, useState } from "react";

import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { Switch } from "@/components/ui/switch";
import { Alert, AlertDescription } from "@/components/ui/alert";
import {
  Select,
  SelectTrigger,
  SelectValue,
  SelectContent,
  SelectItem,
} from "@/components/ui/select";

type FieldType = "string" | "number" | "boolean" | "json";

function fieldTypeOf(value: unknown): FieldType {
  if (typeof value === "boolean") return "boolean";
  if (typeof value === "number") return "number";
  if (typeof value === "string") return "string";
  return "json";
}

interface Field {
  key: string;
  type: FieldType;
  // The live value for string/number/boolean; the raw JSON text for
  // "json" fields — kept as text while editing so an in-progress,
  // momentarily-invalid edit doesn't get silently discarded keystroke by
  // keystroke.
  value: string | number | boolean;
  jsonText: string;
  jsonError: string | null;
}

function toFields(settings: Record<string, unknown>, excludeKeys: string[]): Field[] {
  return Object.entries(settings)
    .filter(([key]) => !excludeKeys.includes(key))
    .map(([key, value]) => {
      const type = fieldTypeOf(value);
      return {
        key,
        type,
        value: type === "json" ? "" : (value as string | number | boolean),
        jsonText: type === "json" ? JSON.stringify(value, null, 2) : "",
        jsonError: null,
      };
    });
}

// EffectiveSettingsForm renders one control per top-level key of an
// arbitrary settings object, inferring the control from that value's own
// JS type — string -> text input, boolean -> toggle, number -> number
// input, anything else (array/object) -> a small JSON field scoped to
// just that key. No fixed schema to maintain: a brand-new setting key
// this build has never heard of still gets a sensible control the
// moment it exists, the same way tenancy.EffectiveSettings itself is a
// genuinely freeform map with "no specific setting keys defined" at the
// storage layer.
//
// excludeKeys omits keys that already have their own dedicated section
// elsewhere on the page (e.g. disabled_ecosystems — see
// EcosystemAccessSection) — surfacing them a second time here would just
// invite the two controls to fight over the same value.
export function EffectiveSettingsForm({
  settings,
  excludeKeys = [],
  onSave,
  saving,
  disabled,
  disabledReason,
}: {
  settings: Record<string, unknown>;
  excludeKeys?: string[];
  onSave: (next: Record<string, unknown>) => void;
  saving?: boolean;
  disabled?: boolean;
  disabledReason?: string;
}) {
  const [fields, setFields] = useState<Field[]>(() => toFields(settings, excludeKeys));
  const [newKey, setNewKey] = useState("");
  const [newType, setNewType] = useState<FieldType>("string");

  useEffect(() => {
    setFields(toFields(settings, excludeKeys));
    // excludeKeys is a small, effectively-static prop (the caller's own
    // fixed list of known keys) — comparing settings alone avoids
    // resetting the draft's in-progress edits every render from a new
    // array literal.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [settings]);

  function updateField(index: number, patch: Partial<Field>) {
    setFields((prev) => prev.map((f, i) => (i === index ? { ...f, ...patch } : f)));
  }

  function removeField(index: number) {
    setFields((prev) => prev.filter((_, i) => i !== index));
  }

  function addField() {
    const key = newKey.trim();
    if (!key || fields.some((f) => f.key === key)) return;
    const defaults: Record<FieldType, Field["value"]> = {
      string: "",
      number: 0,
      boolean: false,
      json: "",
    };
    setFields((prev) => [
      ...prev,
      {
        key,
        type: newType,
        value: defaults[newType],
        jsonText: newType === "json" ? "{}" : "",
        jsonError: null,
      },
    ]);
    setNewKey("");
  }

  const hasJSONError = fields.some((f) => f.type === "json" && f.jsonError);

  function handleSave() {
    const next: Record<string, unknown> = {};
    for (const f of fields) {
      if (f.type === "json") {
        try {
          next[f.key] = JSON.parse(f.jsonText || "null");
        } catch {
          updateField(fields.indexOf(f), { jsonError: "Invalid JSON" });
          return;
        }
      } else {
        next[f.key] = f.value;
      }
    }
    onSave(next);
  }

  return (
    <div className="space-y-4">
      {disabled && disabledReason && (
        <Alert>
          <AlertDescription>{disabledReason}</AlertDescription>
        </Alert>
      )}

      {fields.length === 0 && (
        <p className="text-sm text-text-muted">Nothing set yet.</p>
      )}

      <div className="space-y-3">
        {fields.map((f, i) => (
          <div key={f.key} className="flex items-start gap-3">
            <Label className="w-40 shrink-0 pt-2.5 font-mono text-xs">{f.key}</Label>
            <div className="min-w-0 flex-1">
              {f.type === "boolean" && (
                <Switch
                  checked={f.value as boolean}
                  onCheckedChange={(v) => updateField(i, { value: v })}
                  disabled={disabled}
                  aria-label={f.key}
                />
              )}
              {f.type === "string" && (
                <Input
                  value={f.value as string}
                  onChange={(e) => updateField(i, { value: e.target.value })}
                  disabled={disabled}
                  aria-label={f.key}
                />
              )}
              {f.type === "number" && (
                <Input
                  type="number"
                  value={f.value as number}
                  onChange={(e) => updateField(i, { value: e.target.valueAsNumber || 0 })}
                  disabled={disabled}
                  aria-label={f.key}
                />
              )}
              {f.type === "json" && (
                <>
                  <textarea
                    value={f.jsonText}
                    onChange={(e) =>
                      updateField(i, { jsonText: e.target.value, jsonError: null })
                    }
                    disabled={disabled}
                    rows={3}
                    spellCheck={false}
                    aria-label={f.key}
                    aria-invalid={!!f.jsonError}
                    className="w-full rounded-[var(--radius)] border border-border-strong bg-surface p-2 font-mono text-xs text-text focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-accent aria-[invalid=true]:border-danger disabled:cursor-not-allowed disabled:opacity-50"
                  />
                  {f.jsonError && (
                    <p className="mt-1 text-xs text-danger">{f.jsonError}</p>
                  )}
                </>
              )}
            </div>
            {!disabled && (
              <Button
                type="button"
                variant="ghost"
                size="sm"
                aria-label={`Remove ${f.key}`}
                onClick={() => removeField(i)}
              >
                Remove
              </Button>
            )}
          </div>
        ))}
      </div>

      {!disabled && (
        <div className="flex items-end gap-2 border-t border-border pt-3.5">
          <div className="flex-1 space-y-1.5">
            <Label htmlFor="new-setting-key" className="text-xs">
              Add a setting
            </Label>
            <Input
              id="new-setting-key"
              value={newKey}
              onChange={(e) => setNewKey(e.target.value)}
              placeholder="setting_key"
            />
          </div>
          <Select value={newType} onValueChange={(v) => setNewType(v as FieldType)}>
            <SelectTrigger className="w-32" aria-label="New setting type">
              <SelectValue />
            </SelectTrigger>
            <SelectContent>
              <SelectItem value="string">Text</SelectItem>
              <SelectItem value="number">Number</SelectItem>
              <SelectItem value="boolean">Toggle</SelectItem>
              <SelectItem value="json">JSON</SelectItem>
            </SelectContent>
          </Select>
          <Button type="button" variant="outline" onClick={addField} disabled={!newKey.trim()}>
            Add
          </Button>
        </div>
      )}

      {!disabled && (
        <div className="flex justify-end pt-1">
          <Button type="button" onClick={handleSave} disabled={saving || hasJSONError}>
            {saving ? "Saving…" : "Save settings"}
          </Button>
        </div>
      )}
    </div>
  );
}
