import { Button } from "@/components/button";
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuSeparator,
  DropdownMenuTrigger,
} from "@/components/dropdown-menu";
import { EcosystemTile, ECOSYSTEM_NAMES } from "@/components/ecosystem-tile";
import { Icon } from "@/components/icon";
import { suppressTooltipFocus } from "@/components/tooltip";
import { toast } from "@/components/toast";
import { VerdictPill, type Verdict } from "@/components/verdict-pill";

import { SERVER_TO_TILE } from "../package-browser/ecosystem-map";
import type { Decision } from "../../lib/types-package-detail";
import { packageDetailMessages as t } from "./package-detail.messages";

const VERDICT: Record<Decision, Verdict> = {
  allow: "allowed",
  quarantine: "quarantined",
  block: "blocked",
};

/** The design-system tile for a server ecosystem id; an unknown one is named as sent. */
export function tileProps(ecosystem: string) {
  // npm-published is npm's own self-published rows.
  const id = ecosystem === "npm-published" ? "npm" : ecosystem;
  const tile = SERVER_TO_TILE[id];
  return tile
    ? ({ ecosystem: tile } as const)
    : ({ ecosystem: "unknown", name: ecosystem } as const);
}

export function ecosystemName(ecosystem: string): string {
  const tile = SERVER_TO_TILE[ecosystem === "npm-published" ? "npm" : ecosystem];
  return tile ? ECOSYSTEM_NAMES[tile] : ecosystem;
}

export interface HeaderActions {
  onDownload: () => void;
  downloading: boolean;
  /** Set when there is nothing to download (a tag-only image) or no row is loaded yet. */
  downloadDisabled: boolean;
  downloadTitle?: string;
  installCommand?: string;
  onGovernance: () => void;
  /** Why Isolate/Denylist are unavailable to this person, if they are. */
  governanceUnavailable?: string;
}

export function PackageHeader({
  name,
  ecosystem,
  versionText,
  decision,
  reasons,
  actions,
}: {
  name: string;
  ecosystem: string;
  versionText?: string;
  decision?: Decision;
  reasons?: readonly string[];
  actions: HeaderActions | null;
}) {
  const reason =
    decision && decision !== "allow"
      ? reasons && reasons.length > 0
        ? reasons.join("; ")
        : t.verdictReasonFallback[decision]
      : undefined;
  return (
    <header
      data-slot="package-detail-header"
      className="flex flex-wrap items-start justify-between gap-x-4 gap-y-3"
    >
      <div className="flex min-w-0 items-start gap-3">
        <EcosystemTile {...tileProps(ecosystem)} variant="glyph" size="lg" />
        <div className="flex min-w-0 flex-col gap-1">
          <h2 className="min-w-0 break-words text-page-mono text-fg-default">
            {name}
          </h2>
          <p className="text-small text-fg-muted">
            {ecosystemName(ecosystem)}
            {versionText ? (
              <>
                <span aria-hidden="true"> · </span>
                <span className="text-mono-small">{versionText}</span>
              </>
            ) : null}
          </p>
          {decision ? (
            <VerdictPill
              variant="header"
              verdict={VERDICT[decision]}
              reason={reason}
            />
          ) : null}
        </div>
      </div>
      {actions ? <ActionsMenu {...actions} /> : null}
    </header>
  );
}

function ActionsMenu({
  onDownload,
  downloading,
  downloadDisabled,
  downloadTitle,
  installCommand,
  onGovernance,
  governanceUnavailable,
}: HeaderActions) {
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
          {downloading ? t.downloadPreparing : t.download}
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
          {t.copyPermalink}
        </DropdownMenuItem>
        <DropdownMenuSeparator />
        <DropdownMenuItem
          icon={<Icon name="attention" size={16} />}
          unavailable={unavailable}
          onSelect={onGovernance}
        >
          {t.isolate}
        </DropdownMenuItem>
        <DropdownMenuItem
          variant="danger"
          icon={<Icon name="octagon-stop" size={16} />}
          unavailable={unavailable}
          onSelect={onGovernance}
        >
          {t.denylist}
        </DropdownMenuItem>
      </DropdownMenuContent>
    </DropdownMenu>
  );
}
