import { Select, SelectTrigger, SelectValue, SelectContent, SelectItem } from "@/components/ui/select";
import { SEVERITY_LEVELS, SEVERITY_RANK, type SeverityLevel } from "@/lib/severity";

// SeveritySelect picks one of the four real threshold values — no
// "never" option (severity values alone don't express that; "never
// blocks" is what leaving the whole source disabled, or never setting
// blockAt at all, already means — see decisionAt's own doc). minLevel,
// when given, drops every option ranked below it — the same constraint
// internal/tenancy.floorMergeSeverity enforces server-side, made visible
// here rather than letting a tenant pick a value the backend will just
// silently pull back up to the floor.
export function SeveritySelect({
  value,
  onValueChange,
  disabled,
  id,
  minLevel,
}: {
  value: SeverityLevel;
  onValueChange: (next: SeverityLevel) => void;
  disabled?: boolean;
  id?: string;
  minLevel?: SeverityLevel;
}) {
  const options = minLevel
    ? SEVERITY_LEVELS.filter((level) => SEVERITY_RANK[level] >= SEVERITY_RANK[minLevel])
    : SEVERITY_LEVELS;

  return (
    <Select value={value} onValueChange={(v) => onValueChange(v as SeverityLevel)} disabled={disabled}>
      <SelectTrigger id={id} className="h-8 min-h-0 w-32 text-xs">
        <SelectValue />
      </SelectTrigger>
      <SelectContent>
        {options.map((level) => (
          <SelectItem key={level} value={level}>
            {level}
          </SelectItem>
        ))}
      </SelectContent>
    </Select>
  );
}
