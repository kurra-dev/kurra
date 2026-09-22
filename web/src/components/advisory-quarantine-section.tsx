import { Lock } from "lucide-react";

import { Switch } from "@/components/ui/switch";
import { Label } from "@/components/ui/label";
import { SeveritySelect } from "@/components/severity-select";
import { SeverityPreviewStrip } from "@/components/severity-preview-strip";
import { isSeverityLevel, floorMergeSeverity, type SeverityLevel } from "@/lib/severity";
import {
  NPM_ADVISORY_QUARANTINE_SEVERITY_KEY,
  NPM_ADVISORY_BLOCK_SEVERITY_KEY,
  OSV_QUARANTINE_SEVERITY_KEY,
  OSV_BLOCK_SEVERITY_KEY,
} from "@/lib/advisory-settings-keys";

// defaultQuarantineAt/defaultBlockAt are shown (not yet saved) the
// moment a tenant turns a source on with no thresholds configured yet —
// a reasonable starting point, not the backend's own "unset" fail-open
// posture (evaluate.go's own default of "never block" when block is
// unset), since a tenant that just opted in almost certainly wants
// *some* real enforcement, not a silently-inert toggle.
const DEFAULT_QUARANTINE_AT: SeverityLevel = "high";
const DEFAULT_BLOCK_AT: SeverityLevel = "critical";

interface SourceConfig {
  name: string;
  scope: string;
  enabledKey: string;
  quarantineKey: string;
  blockKey: string;
  blockFirstPullKey: string;
  failClosedKey: string;
}

const SOURCES: SourceConfig[] = [
  {
    name: "npm advisories",
    scope: "registry.npmjs.org's own feed",
    enabledKey: "npm_advisory_quarantine_enabled",
    quarantineKey: NPM_ADVISORY_QUARANTINE_SEVERITY_KEY,
    blockKey: NPM_ADVISORY_BLOCK_SEVERITY_KEY,
    blockFirstPullKey: "npm_advisory_quarantine_block_first_pull",
    failClosedKey: "npm_advisory_quarantine_fail_closed",
  },
  {
    name: "OSV.dev",
    scope: "Cargo · Go · Maven · NuGet",
    enabledKey: "osv_quarantine_enabled",
    quarantineKey: OSV_QUARANTINE_SEVERITY_KEY,
    blockKey: OSV_BLOCK_SEVERITY_KEY,
    blockFirstPullKey: "osv_quarantine_block_first_pull",
    failClosedKey: "osv_quarantine_fail_closed",
  },
];

// keysOwnedByThisSection is every settings key AdvisoryQuarantineSection
// takes over — pass this to EffectiveSettingsForm's excludeKeys once
// this section is wired in, same graduation as disabled_ecosystems'
// own exclusion once EcosystemAccessSection took it over.
export const ADVISORY_QUARANTINE_SETTINGS_KEYS: string[] = SOURCES.flatMap((s) => [
  s.enabledKey,
  s.quarantineKey,
  s.blockKey,
  s.blockFirstPullKey,
  s.failClosedKey,
]);

function severityOrDefault(
  settings: Record<string, unknown>,
  key: string,
  fallback: SeverityLevel,
): SeverityLevel {
  const v = settings[key];
  return isSeverityLevel(v) ? v : fallback;
}

// AdvisoryQuarantineSection is the tenant-facing half of "tune what the
// thresholds are per tenant/org" — two independently-configured data
// sources (npm's own advisories, OSV.dev for cargo/go/maven/nuget),
// each with an enable switch and two severity thresholds. settings is
// the tenant's own raw (unmerged) settings map, same convention every
// other section on this screen edits — see tenant-settings.tsx's own
// doc comment on why. orgSettings is the organization's own raw
// settings, read-only here: used only to show the floor a value is
// currently under (internal/tenancy.EffectiveSettings gives these four
// keys floor, not flat-override, semantics — see its own doc), never
// written to from this screen.
export function AdvisoryQuarantineSection({
  settings,
  orgSettings,
  onSave,
  saving,
  disabled,
}: {
  settings: Record<string, unknown>;
  orgSettings: Record<string, unknown>;
  onSave: (next: Record<string, unknown>) => void;
  saving: boolean;
  disabled?: boolean;
}) {
  return (
    <div className="divide-y divide-border">
      {SOURCES.map((source, i) => (
        <SourceBlock
          key={source.enabledKey}
          source={source}
          settings={settings}
          orgSettings={orgSettings}
          onSave={onSave}
          saving={saving}
          disabled={disabled}
          className={i === 0 ? "pb-4" : "pt-4"}
        />
      ))}
    </div>
  );
}

function SourceBlock({
  source,
  settings,
  orgSettings,
  onSave,
  saving,
  disabled,
  className,
}: {
  source: SourceConfig;
  settings: Record<string, unknown>;
  orgSettings: Record<string, unknown>;
  onSave: (next: Record<string, unknown>) => void;
  saving: boolean;
  disabled?: boolean;
  className?: string;
}) {
  const enabled = settings[source.enabledKey] === true;
  const quarantineAt = severityOrDefault(settings, source.quarantineKey, DEFAULT_QUARANTINE_AT);
  const blockAt = severityOrDefault(settings, source.blockKey, DEFAULT_BLOCK_AT);
  const blockFirstPull = settings[source.blockFirstPullKey] === true;
  const failClosed = settings[source.failClosedKey] === true;

  const quarantineFloor = orgSettings[source.quarantineKey];
  const blockFloor = orgSettings[source.blockKey];
  const effectiveQuarantineAt = floorMergeSeverity(quarantineFloor, quarantineAt) ?? quarantineAt;
  const effectiveBlockAt = floorMergeSeverity(blockFloor, blockAt) ?? blockAt;

  const isDisabled = disabled || saving;

  function save(patch: Record<string, unknown>) {
    onSave({ ...settings, ...patch });
  }

  return (
    <div className={className}>
      <div className="mb-2.5 flex items-baseline justify-between gap-3">
        <span className="text-sm font-semibold">{source.name}</span>
        <span className="text-xs text-text-faint">{source.scope}</span>
      </div>

      <div className="flex items-center justify-between gap-3 py-1">
        <Label htmlFor={`${source.enabledKey}-switch`} className="text-sm font-normal">
          Enabled
        </Label>
        <Switch
          id={`${source.enabledKey}-switch`}
          checked={enabled}
          onCheckedChange={(v) =>
            save({
              [source.enabledKey]: v,
              [source.quarantineKey]: effectiveQuarantineAt,
              [source.blockKey]: effectiveBlockAt,
            })
          }
          disabled={isDisabled}
          aria-label={`${source.name} ${enabled ? "enabled" : "disabled"}`}
        />
      </div>

      {enabled && (
        <>
          <ThresholdRow
            label="Quarantine at"
            value={effectiveQuarantineAt}
            floor={quarantineFloor}
            disabled={isDisabled}
            onChange={(v) => save({ [source.quarantineKey]: v })}
          />
          <ThresholdRow
            label="Block at"
            value={effectiveBlockAt}
            floor={blockFloor}
            disabled={isDisabled}
            onChange={(v) => save({ [source.blockKey]: v })}
          />

          <div className="mt-3">
            <SeverityPreviewStrip quarantineAt={effectiveQuarantineAt} blockAt={effectiveBlockAt} />
          </div>

          <div className="mt-3 flex flex-wrap gap-x-5 gap-y-1.5 border-t border-dashed border-border pt-3">
            <label className="flex items-center gap-2 text-xs text-text-muted">
              <Switch
                checked={blockFirstPull}
                onCheckedChange={(v) => save({ [source.blockFirstPullKey]: v })}
                disabled={isDisabled}
                aria-label="Block first pull"
              />
              Block first pull
            </label>
            <label className="flex items-center gap-2 text-xs text-text-muted">
              <Switch
                checked={failClosed}
                onCheckedChange={(v) => save({ [source.failClosedKey]: v })}
                disabled={isDisabled}
                aria-label="Fail closed on check error"
              />
              Fail closed on check error
            </label>
          </div>
        </>
      )}
    </div>
  );
}

function ThresholdRow({
  label,
  value,
  floor,
  disabled,
  onChange,
}: {
  label: string;
  value: SeverityLevel;
  floor: unknown;
  disabled?: boolean;
  onChange: (next: SeverityLevel) => void;
}) {
  const minLevel = isSeverityLevel(floor) ? floor : undefined;

  return (
    <div className="py-1">
      <div className="flex items-center justify-between gap-3">
        <Label className="text-sm font-normal">{label}</Label>
        <SeveritySelect value={value} onValueChange={onChange} disabled={disabled} minLevel={minLevel} />
      </div>
      {minLevel && (
        <p className="mt-1 flex items-center gap-1.5 text-[11px] text-text-faint">
          <Lock aria-hidden="true" className="size-2.5" />
          Your organization requires at least {minLevel}
        </p>
      )}
    </div>
  );
}
