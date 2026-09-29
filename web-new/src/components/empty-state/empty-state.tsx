import { useEffect, useRef, type ComponentProps, type ReactNode } from "react";

import { Button } from "@/components/button";
import { Icon, type IconName } from "@/components/icon";
import { Link } from "@/components/link";
import { useAnnounce, useMergedRef, warnOnce } from "@/hooks";
import { cn } from "@/lib/utils";

import {
  emptyStateMessages,
  type EmptyStateMessages,
} from "./empty-state.messages";
import {
  emptyStateActions,
  emptyStateGlyph,
  emptyStateVariants,
} from "./empty-state.variants";

export type { EmptyStateMessages };

export type EmptyStateAction =
  | {
      label: string;
      onSelect: () => void | Promise<void>;
      href?: never;
      unavailable?: { reason: ReactNode };
    }
  | {
      label: string;
      href: string;
      onSelect?: never;
      unavailable?: { reason: ReactNode };
    };

type EmptyStateBase = Omit<ComponentProps<"div">, "title" | "children"> & {
  size?: "sm" | "md";
  icon?: IconName;
  title: string;
  description: string;
  level?: 2 | 3 | 4 | 5 | 6;
  docsLink?: { href: string; label: string };
  loading?: boolean;
  messages?: Partial<EmptyStateMessages>;
};

export type EmptyStateProps = EmptyStateBase &
  (
    | { variant?: "first-use"; action: EmptyStateAction }
    | { variant: "no-results"; action?: EmptyStateAction }
    | { variant: "all-clear"; action?: never }
    | {
        variant: "locked";
        feature: string;
        licenseNeed: string;
        action?: EmptyStateAction;
      }
    | {
        variant: "no-permission";
        action: EmptyStateAction & { unavailable: { reason: ReactNode } };
      }
  );

type Variant = NonNullable<EmptyStateProps["variant"]>;

const DEFAULT_ICON: Record<Variant, IconName> = {
  "first-use": "package",
  "no-results": "search",
  "all-clear": "check",
  locked: "lock",
  "no-permission": "lock",
};

const MAX_TITLE = 60;
const MAX_DESCRIPTION = 140;
const GLYPH_PX = { md: 48, sm: 20 } as const;

// `code` spans in the sentence (a permission name) render in the mono style.
function renderDescription(text: string): ReactNode {
  return text.split("`").map((part, i) =>
    i % 2 === 1 ? (
      <span key={i} className="font-mono tabular-nums">
        {part}
      </span>
    ) : (
      part
    ),
  );
}

function ActionControl({
  action,
  variant,
}: {
  action: EmptyStateAction;
  variant: Variant;
}) {
  const unavailable = action.unavailable;
  if (variant === "locked" && action.href !== undefined) {
    return (
      <Link href={action.href} {...(unavailable ? { unavailable } : {})}>
        {action.label}
      </Link>
    );
  }
  const kind = variant === "first-use" ? "primary" : "secondary";
  if (action.href !== undefined) {
    return (
      <Button asChild variant={kind} {...(unavailable ? { unavailable } : {})}>
        <a href={action.href}>{action.label}</a>
      </Button>
    );
  }
  return (
    <Button
      variant={kind}
      onClick={action.onSelect}
      className="@max-cq-sm/vp:w-full"
      {...(unavailable ? { unavailable } : {})}
    >
      {action.label}
    </Button>
  );
}

export function EmptyState(props: EmptyStateProps) {
  const {
    variant = "first-use",
    size = "md",
    icon,
    title,
    description,
    level = 3,
    action,
    docsLink,
    loading = false,
    messages,
    feature,
    licenseNeed,
    className,
    ref,
    ...rest
  } = props as EmptyStateBase & {
    variant?: Variant;
    action?: EmptyStateAction;
    feature?: string;
    licenseNeed?: string;
  };

  const own = useRef<HTMLDivElement | null>(null);
  const merged = useMergedRef<HTMLDivElement>(own, ref);
  const announce = useAnnounce();
  const copy = { ...emptyStateMessages, ...messages };

  useEffect(() => {
    if (loading || variant !== "no-results") return;
    // A tick later: the provider is not ready until its own effect has run (the handoff notes).
    const id = setTimeout(
      () =>
        announce(copy.noResultsAnnouncement, {
          politeness: "polite",
          key: "empty-state:no-results",
        }),
      0,
    );
    return () => clearTimeout(id);
    // Mount only (CC-41, open question 5).
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [loading, variant]);

  useEffect(() => {
    if (loading) return;
    if (description.trim() === "")
      warnOnce(
        "empty-state-description",
        "An empty state needs a description (EMP-03).",
      );
    if (title.length > MAX_TITLE)
      warnOnce(
        "empty-state-title",
        `An empty state title is ${MAX_TITLE} characters or fewer (EMP-06).`,
      );
    if (description.length > MAX_DESCRIPTION)
      warnOnce(
        "empty-state-length",
        `An empty state description is ${MAX_DESCRIPTION} characters or fewer (EMP-06).`,
      );
    if (title.includes("!") || description.includes("!"))
      warnOnce(
        "empty-state-bang",
        "An empty state uses no exclamation marks (EMP-06).",
      );
  }, [loading, title, description]);

  useEffect(() => {
    const el = own.current;
    if (!el || loading || variant !== "first-use") return;
    const scope: ParentNode =
      el.closest('[role="dialog"], main') ?? el.ownerDocument;
    const others = Array.from(
      scope.querySelectorAll(
        '[data-slot="button"][data-variant="primary"]:not([data-unavailable])',
      ),
    ).filter((b) => !el.contains(b));
    if (others.length > 0)
      warnOnce(
        "empty-state-primary",
        "A second primary button is in this view; demote the page header primary (EMP-02).",
      );
  });

  if (loading) return null;

  const Heading = `h${level}` as "h2";
  return (
    <div
      {...rest}
      ref={merged}
      data-slot="empty-state"
      data-variant={variant}
      data-size={size}
      className={cn(emptyStateVariants({ size }), className)}
    >
      <span data-slot="empty-state-icon" className="contents">
        <Icon
          name={icon ?? DEFAULT_ICON[variant]}
          size={size === "md" ? The glyph sizing notes : GLYPH_PX.sm}
          className={emptyStateGlyph({ size })}
        />
      </span>
      <Heading
        data-slot="empty-state-title"
        className="m-0 text-sub text-fg-default"
      >
        {title}
      </Heading>
      <p
        data-slot="empty-state-description"
        className="m-0 max-w-[min(var(--x-empty-state-text-max),100%)] text-body text-fg-muted"
      >
        {renderDescription(description)}
      </p>
      {variant === "locked" && feature !== undefined ? (
        <span data-slot="empty-state-locked" className="sr-only">
          {feature}. {copy.lockedChip(licenseNeed ?? "")}
        </span>
      ) : null}
      {action || docsLink ? (
        <div className={emptyStateActions({ size })}>
          {action ? (
            <span data-slot="empty-state-action" className="contents">
              <ActionControl action={action} variant={variant} />
            </span>
          ) : null}
          {docsLink ? (
            <span data-slot="empty-state-docs" className="contents">
              <Link href={docsLink.href}>{docsLink.label}</Link>
            </span>
          ) : null}
        </div>
      ) : null}
    </div>
  );
}
