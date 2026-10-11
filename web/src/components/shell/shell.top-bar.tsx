import {
  Fragment,
  useEffect,
  useId,
  useRef,
  useState,
  type KeyboardEvent,
} from "react";

import {
  AnchoredOverlay,
  AnchoredOverlayContent,
  AnchoredOverlayTrigger,
  useAnchoredOverlay,
} from "@/components/anchored-overlay";
import { AvatarButton } from "@/components/avatar";
import { DrawerTrigger } from "@/components/drawer";
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuGroup,
  DropdownMenuGroupLabel,
  DropdownMenuItem,
  DropdownMenuSeparator,
  DropdownMenuTrigger,
} from "@/components/dropdown-menu";
import { Icon } from "@/components/icon";
import { IconButton } from "@/components/icon-button";
import { useKeyboardShortcutSheet } from "@/components/keyboard-shortcut-sheet";
import { SearchField, SearchTrigger } from "@/components/search-field";
import { useMeasureSticky } from "@/components/sticky-regions";
import { Tooltip, TooltipContent, TooltipTrigger } from "@/components/tooltip";
import { useAnnounce, useIsTruncated } from "@/hooks";
import { cn } from "@/lib/utils";

import { useShellInternal } from "./shell.context";
import { moveFocus } from "./shell.roving";
import type {
  ShellAccountData,
  ShellHelp,
  ShellScopeChange,
  ShellScopeData,
  ShellScopeOption,
} from "./shell.types";
import {
  menuButtonClass,
  scopeHeadingClass,
  scopeMonoClass,
  scopeOptionClass,
  ruleClass,
  scopeOrgClass,
  scopePopClass,
  scopeSepClass,
  scopeTenantClass,
  scopeTriggerClass,
  spacerClass,
  topBarClass,
  topSearchClass,
  topSearchIconClass,
} from "./shell.variants";

/** Above this many Tenants a filter field shows (G-77). */
const FILTER_ABOVE = 12;
// eslint-disable-next-line lingui/no-unlocalized-strings -- aria-keyshortcuts value, not text
const PALETTE_KEYS = "Control+K Meta+K";

function ScopeOptions({
  heading,
  label,
  options,
  selectedId,
  mono,
  onPick,
}: {
  heading: string;
  label: string;
  options: readonly ShellScopeOption[];
  selectedId: string;
  mono?: boolean;
  onPick: (option: ShellScopeOption) => void;
}) {
  const headingId = useId();
  return (
    <div role="group" aria-labelledby={headingId} data-slot="shell-scope-group">
      <div id={headingId} className={scopeHeadingClass}>
        {heading}
      </div>
      <div
        role="listbox"
        aria-label={label}
        onKeyDown={(e: KeyboardEvent<HTMLDivElement>) =>
          moveFocus(e, e.currentTarget, '[role="option"]')
        }
      >
        {options.map((option) => (
          <button
            key={option.id}
            type="button"
            role="option"
            aria-selected={option.id === selectedId}
            className={scopeOptionClass}
            onClick={() => onPick(option)}
          >
            <span className={cn("min-w-0 truncate", mono && scopeMonoClass)}>
              {option.name}
            </span>
            {option.id === selectedId ? (
              <span className="ms-auto grid text-brand">
                <Icon name="check" size={16} />
              </span>
            ) : null}
          </button>
        ))}
      </div>
    </div>
  );
}

/** The two lists and the link of the scope popover (Organization only when passed, then Tenant). */
export function ShellScopePanel({
  scope,
  onChange,
}: {
  scope: ShellScopeData;
  onChange: (next: ShellScopeChange) => void;
}) {
  // eslint-disable-next-line lingui/no-unlocalized-strings -- developer-facing part name in an error
  const { messages, renderLink } = useShellInternal("Scope");
  const [query, setQuery] = useState("");
  const many = scope.tenants.length > FILTER_ABOVE;
  const needle = query.trim().toLowerCase();
  const tenants = needle
    ? scope.tenants.filter((t) => t.name.toLowerCase().includes(needle))
    : scope.tenants;
  return (
    <>
      {scope.organizations ? (
        <ScopeOptions
          heading={messages.organizationHeading}
          label={messages.organizationHeading}
          options={scope.organizations}
          selectedId={scope.organization.id}
          onPick={(o) =>
            onChange({ organizationId: o.id, tenantId: scope.tenant.id })
          }
        />
      ) : null}
      {many ? (
        <SearchField
          aria-label={messages.filterTenantsLabel}
          shortcut={false}
          query={query}
          onQueryChange={setQuery}
          className="mt-2"
        />
      ) : null}
      <ScopeOptions
        heading={messages.tenantHeading}
        label={messages.scopeListLabel}
        options={tenants}
        selectedId={scope.tenant.id}
        mono
        onPick={(t) =>
          onChange({ organizationId: scope.organization.id, tenantId: t.id })
        }
      />
      {scope.manageHref ? (
        <>
          <div aria-hidden="true" className={ruleClass} />
          {renderLink({
            href: scope.manageHref,
            className: scopeOptionClass,
            children: messages.manageTenantsLabel,
          })}
        </>
      ) : null}
    </>
  );
}

function ScopeBody({
  scope,
  onChange,
}: {
  scope: ShellScopeData;
  onChange: (next: ShellScopeChange) => void;
}) {
  const overlay = useAnchoredOverlay();
  return (
    <ShellScopePanel
      scope={scope}
      onChange={(next) => {
        overlay.close("select");
        onChange(next);
      }}
    />
  );
}

/** Organization then Tenant on every screen (SHL-14, G-50); the Tenant name alone under 768. */
function ScopeSwitcher({
  scope,
  onScopeChange,
}: {
  scope: ShellScopeData;
  onScopeChange?: (next: ShellScopeChange) => void;
}) {
  // eslint-disable-next-line lingui/no-unlocalized-strings -- developer-facing part name in an error
  const { messages } = useShellInternal("Scope");
  const announce = useAnnounce();
  const { ref: tenantRef, truncated } = useIsTruncated<HTMLSpanElement>();
  const pending = useRef(false);
  const last = useRef(scope.tenant.id);
  useEffect(() => {
    if (last.current === scope.tenant.id) return;
    last.current = scope.tenant.id;
    if (!pending.current) return;
    pending.current = false;
    announce(messages.scopeChangedAnnouncement(scope.tenant.name), {
      politeness: "polite",
      key: "shell:scope",
    });
  }, [scope.tenant.id, scope.tenant.name, announce, messages]);

  return (
    <AnchoredOverlay owner="popover">
      <Tooltip
        kind="explanation"
        describedBy="never"
        open={truncated ? undefined : false}
      >
        <TooltipTrigger>
          <AnchoredOverlayTrigger
            data-slot="shell-scope"
            aria-label={messages.scopeName(
              scope.organization.name,
              scope.tenant.name,
            )}
            className={scopeTriggerClass}
          >
            <span className={scopeOrgClass}>{scope.organization.name}</span>
            <span aria-hidden="true" className={scopeSepClass}>
              /
            </span>
            <span ref={tenantRef} className={scopeTenantClass}>
              {scope.tenant.name}
            </span>
            <Icon name="chevron-down" size={12} />
          </AnchoredOverlayTrigger>
        </TooltipTrigger>
        <TooltipContent>{scope.tenant.name}</TooltipContent>
      </Tooltip>
      <AnchoredOverlayContent
        role="dialog"
        aria-label={messages.scopeTitle}
        data-slot="shell-scope-popover"
        data-density="comfortable"
        className={scopePopClass}
      >
        <ScopeBody
          scope={scope}
          onChange={(next) => {
            pending.current = true;
            onScopeChange?.(next);
          }}
        />
      </AnchoredOverlayContent>
    </AnchoredOverlay>
  );
}

function HelpControl({ help }: { help: ShellHelp | undefined }) {
  // eslint-disable-next-line lingui/no-unlocalized-strings -- developer-facing part name in an error
  const { messages, renderLink } = useShellInternal("Help");
  const sheet = useKeyboardShortcutSheet();
  if (help?.href) {
    return (
      <IconButton asChild aria-label={messages.helpLabel}>
        {renderLink({
          href: help.href,
          "data-shell-part": "help",
          children: <Icon name="info" size={16} />,
        })}
      </IconButton>
    );
  }
  return (
    <IconButton
      aria-label={messages.helpLabel}
      aria-haspopup="dialog"
      data-shell-part="help"
      onClick={() => sheet.setOpen(true)}
    >
      <Icon name="info" size={16} />
    </IconButton>
  );
}

function AccountMenu({ account }: { account: ShellAccountData }) {
  // eslint-disable-next-line lingui/no-unlocalized-strings -- developer-facing part name in an error
  const { messages, renderLink } = useShellInternal("Account");
  return (
    <DropdownMenu>
      <DropdownMenuTrigger asChild>
        <AvatarButton
          aria-label={messages.accountMenuLabel}
          name={account.name}
          src={account.imageSrc}
          data-shell-part="account"
        />
      </DropdownMenuTrigger>
      <DropdownMenuContent align="end">
        <DropdownMenuGroup>
          <DropdownMenuGroupLabel className="normal-case">
            {account.name}
          </DropdownMenuGroupLabel>
          {account.items.map((item) => {
            const icon = item.icon ? (
              <Icon name={item.icon} size={16} />
            ) : undefined;
            return (
              <Fragment key={item.id}>
                {item.separatorBefore ? <DropdownMenuSeparator /> : null}
                {item.href ? (
                  <DropdownMenuItem
                    asChild
                    highlight="subtle"
                    icon={icon}
                    textValue={item.label}
                    onSelect={() => item.onSelect?.()}
                  >
                    {renderLink({ href: item.href, children: item.label })}
                  </DropdownMenuItem>
                ) : (
                  <DropdownMenuItem
                    highlight="subtle"
                    icon={icon}
                    onSelect={() => item.onSelect?.()}
                  >
                    {item.label}
                  </DropdownMenuItem>
                )}
              </Fragment>
            );
          })}
        </DropdownMenuGroup>
      </DropdownMenuContent>
    </DropdownMenu>
  );
}

/** Menu button (under 768), logo, scope, space, search, help, account (SHL-13). */
export function ShellTopBar({
  logo,
  scope,
  account,
  help,
  onScopeChange,
}: {
  logo: React.ReactNode;
  scope: ShellScopeData;
  account: ShellAccountData;
  help: ShellHelp | undefined;
  onScopeChange?: (next: ShellScopeChange) => void;
}) {
  // eslint-disable-next-line lingui/no-unlocalized-strings -- developer-facing part name in an error
  const ctx = useShellInternal("TopBar");
  const { messages } = ctx;
  const barRef = useRef<HTMLElement>(null);
  // The top bar sits above the scrolling panel, so what sticks inside the panel needs no offset for it.
  useMeasureSticky("top-bar", barRef, { overlapsScroller: false });
  return (
    <header
      ref={barRef}
      data-slot="shell-top-bar"
      data-density="comfortable"
      className={topBarClass}
    >
      <DrawerTrigger asChild>
        <IconButton
          aria-label={messages.menuButtonLabel}
          data-shell-part="menu-button"
          className={menuButtonClass}
        >
          <Icon name="menu" size={20} />
        </IconButton>
      </DrawerTrigger>
      <span data-slot="shell-logo" className="flex shrink-0">
        {logo}
      </span>
      <ScopeSwitcher scope={scope} onScopeChange={onScopeChange} />
      <span aria-hidden="true" className={spacerClass} />
      <SearchTrigger
        data-shell-part="search-trigger"
        aria-keyshortcuts={PALETTE_KEYS}
        className={topSearchClass}
        onClick={() => ctx.openCommandPalette?.()}
      />
      <IconButton
        aria-label={messages.searchLabel}
        aria-keyshortcuts={PALETTE_KEYS}
        data-shell-part="search-icon"
        className={topSearchIconClass}
        onClick={() => ctx.openCommandPalette?.()}
      >
        <Icon name="search" size={16} />
      </IconButton>
      <HelpControl help={help} />
      <AccountMenu account={account} />
    </header>
  );
}
