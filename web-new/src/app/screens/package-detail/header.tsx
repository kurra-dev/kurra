import { Button } from "@/components/button";
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuSeparator,
  DropdownMenuTrigger,
} from "@/components/dropdown-menu";
import { EcosystemTile } from "@/components/ecosystem-tile";
import { Icon } from "@/components/icon";
import { suppressTooltipFocus } from "@/components/tooltip";
import { toast } from "@/components/toast";

import type {
  ArtifactUpstream,
  Decision,
} from "../../lib/types-package-detail";
import { ecosystemName, tileProps } from "./ecosystem";
import { usePackageDetailMessages } from "./package-detail.messages";
import type { GovernanceAction, GovernanceEntry } from "./governance-entries";
import { DecisionPill } from "./trust";
import { SourceLink } from "./upstream-links";
import { sourcePackageUrl } from "./upstream-source";

export interface HeaderActions {
  onDownload: () => void;
  downloading: boolean;
  /** Set when there is nothing to download (a tag-only image) or no row is loaded yet. */
  downloadDisabled: boolean;
  downloadTitle?: string;
  installCommand?: string;
  /** The governance entries this verdict allows (Quarantine/Block, or Escalate/Clear on a decided package). */
  governance: GovernanceEntry[];
  onGovernance: (action: GovernanceAction) => void;
  /** Why governance entries are unavailable to this person, if they are. */
  governanceUnavailable?: string;
}

export function PackageHeader({
  name,
  ecosystem,
  upstream,
  version,
  decision,
  reasons,
  actions,
}: {
  name: string;
  ecosystem: string;
  upstream?: ArtifactUpstream;
  version?: string;
  decision?: Decision;
  reasons?: readonly string[];
  actions: HeaderActions | null;
}) {
  const sourceUrl = sourcePackageUrl(ecosystem, name, upstream, version);
  return (
    <header
      data-slot="package-detail-header"
      className="flex flex-wrap items-start justify-between gap-x-4 gap-y-3"
    >
      <div className="flex min-w-0 items-stretch gap-3">
        <EcosystemTile
          {...tileProps(ecosystem)}
          variant="glyph"
          size="lg"
          className="items-stretch [&_[data-slot=ecosystem-tile-mark]]:h-auto [&_[data-slot=ecosystem-tile-mark]]:w-8 @cq-sm/vp:[&_[data-slot=ecosystem-tile-mark]]:w-10"
        />
        <div className="flex min-w-0 flex-col justify-center gap-1">
          <div className="flex min-w-0 flex-wrap items-center gap-x-3 gap-y-1">
            <h2 className="m-0 min-w-0 break-words text-page-mono text-fg-default">
              {name}
            </h2>
            {decision ? (
              <DecisionPill
                variant="header"
                decision={decision}
                reasons={reasons}
              />
            ) : null}
          </div>
          <p className="m-0 text-small text-fg-muted">
            {ecosystemName(ecosystem)}
            {sourceUrl ? (
              <>
                <span aria-hidden="true"> · </span>
                <SourceLink
                  ecosystem={ecosystem}
                  name={name}
                  upstream={upstream}
                  version={version}
                />
              </>
            ) : null}
          </p>
        </div>
      </div>
      {actions ? (
        <div className="shrink-0">
          <ActionsMenu {...actions} />
        </div>
      ) : null}
    </header>
  );
}

function ActionsMenu({
  onDownload,
  downloading,
  downloadDisabled,
  downloadTitle,
  installCommand,
  governance,
  onGovernance,
  governanceUnavailable,
}: HeaderActions) {
  const t = usePackageDetailMessages();
  const copy = (text: string) => {
    void navigator.clipboard?.writeText(text);
    toast.success(t.copied);
  };
  const unavailable = governanceUnavailable
    ? { reason: governanceUnavailable }
    : undefined;
  return (
    <DropdownMenu>
      <DropdownMenuTrigger asChild>
        <Button trailing="chevron">{t.actions}</Button>
      </DropdownMenuTrigger>
      <DropdownMenuContent
        align="end"
        onCloseAutoFocus={() => suppressTooltipFocus()}
      >
        <DropdownMenuItem
          icon={<Icon name="upload" size={16} className="rotate-180" />}
          disabled={downloadDisabled || downloading}
          unavailable={
            downloadDisabled && downloadTitle
              ? { reason: downloadTitle }
              : undefined
          }
          onSelect={onDownload}
        >
          {downloading ? t.downloadPreparing : t.downloadFile}
        </DropdownMenuItem>
        {installCommand ? (
          <DropdownMenuItem
            icon={<Icon name="copy" size={16} />}
            onSelect={() => copy(installCommand)}
          >
            {t.copyInstall}
          </DropdownMenuItem>
        ) : null}
        <DropdownMenuItem
          icon={<Icon name="copy" size={16} />}
          onSelect={() => copy(window.location.href)}
        >
          {t.copyPageLink}
        </DropdownMenuItem>
        {governance.length > 0 ? <DropdownMenuSeparator /> : null}
        {governance.map((entry) => (
          <DropdownMenuItem
            key={entry.action}
            variant={entry.danger ? "danger" : undefined}
            icon={<Icon name={entry.icon} size={16} />}
            unavailable={unavailable}
            onSelect={() => onGovernance(entry.action)}
          >
            {entry.label}
          </DropdownMenuItem>
        ))}
      </DropdownMenuContent>
    </DropdownMenu>
  );
}
