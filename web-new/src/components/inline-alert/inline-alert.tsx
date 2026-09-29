import {
  useEffect,
  useRef,
  type ComponentProps,
  type MouseEvent,
  type ReactNode,
} from "react";

import { Button } from "@/components/button";
import { Icon, type IconName } from "@/components/icon";
import { IconButton } from "@/components/icon-button";
import { useMergedRef, warnOnce } from "@/hooks";
import { cn } from "@/lib/utils";

import {
  inlineAlertMessages,
  type InlineAlertMessages,
} from "./inline-alert.messages";
import {
  inlineAlertGlyphVariants,
  inlineAlertVariants,
} from "./inline-alert.variants";

export type InlineAlertTone = "info" | "success" | "warning" | "error";
export type InlineAlertInsertion = "static" | "dynamic" | "after-action";
export type InlineAlertRole = "status" | "alert" | undefined;

/** No `variant` or `tone` here: the action can never be destructive (ALT-03). */
export type InlineAlertAction = {
  readonly label: string;
  readonly loading?: boolean;
} & (
  | {
      readonly href: string;
      readonly onClick?: (event: MouseEvent<HTMLElement>) => void;
    }
  | { readonly href?: undefined; readonly onClick: () => void }
);

type InlineAlertBaseProps = Omit<ComponentProps<"div">, "role" | "title"> & {
  title?: ReactNode;
  insertion?: InlineAlertInsertion;
  action?: InlineAlertAction;
  messages?: Partial<InlineAlertMessages>;
};

export type InlineAlertProps = InlineAlertBaseProps &
  (
    | { tone?: "info" | "success" | "warning"; onDismiss?: () => void }
    | { tone: "error"; onDismiss?: never }
  );

/** Pure (ALT-05). */
export function inlineAlertRole(
  tone: InlineAlertTone,
  insertion: InlineAlertInsertion,
): InlineAlertRole {
  if (insertion === "static") return undefined;
  if (insertion === "dynamic") return "status";
  return tone === "error" || tone === "warning" ? "alert" : "status";
}

const GLYPH: Record<InlineAlertTone, IconName> = {
  info: "info",
  success: "check",
  warning: "warning",
  error: "error",
};

const MAX_PER_VIEW = 3;
const NESTING = "[data-slot=inline-alert],[data-slot=card],[data-slot=banner]";
const registry = new Map<Element, Set<Element>>();

/** Dev only: ALT-04 (more than 3 per view) and ALT-07 (nesting). */
function useAlertChecks(el: React.RefObject<HTMLDivElement | null>) {
  useEffect(() => {
    const node = el.current;
    if (!node || !import.meta.env.DEV) return;
    if (node.parentElement?.closest(NESTING)) {
      warnOnce(
        "inline-alert-nested",
        "An InlineAlert must not sit inside another alert, card or banner (ALT-07).",
      );
    }
    const view =
      node.closest("[data-slot=dialog-body]") ??
      node.closest("main") ??
      document.body;
    const set = registry.get(view) ?? new Set<Element>();
    registry.set(view, set);
    set.add(node);
    if (set.size > MAX_PER_VIEW) {
      warnOnce(
        "inline-alert-count",
        "At most 3 InlineAlerts per view; put the rest in a list inside one alert (ALT-04).",
      );
    }
    return () => {
      set.delete(node);
      if (set.size === 0) registry.delete(view);
    };
  }, [el]);
}

function labelFor(tone: InlineAlertTone, m: InlineAlertMessages): string {
  return {
    info: m.infoLabel,
    success: m.successLabel,
    warning: m.warningLabel,
    error: m.errorLabel,
  }[tone];
}

/** A message tied to a section, result or form. Glyph, text and tint say the tone (ALT-01). */
export function InlineAlert({
  tone = "info",
  insertion = "static",
  title,
  action,
  onDismiss,
  messages,
  children,
  className,
  ref,
  ...props
}: InlineAlertProps) {
  const own = useRef<HTMLDivElement>(null);
  const merged = useMergedRef<HTMLDivElement>(own, ref);
  useAlertChecks(own);
  const m = { ...inlineAlertMessages, ...messages };
  const role = inlineAlertRole(tone, insertion);
  const summary = insertion === "after-action" && tone === "error";
  const dismissible = onDismiss !== undefined && tone !== "error";

  return (
    <div
      data-slot="inline-alert"
      {...props}
      ref={merged}
      role={role}
      tabIndex={summary ? -1 : props.tabIndex}
      data-tone={tone}
      className={cn(
        inlineAlertVariants({ tone }),
        insertion === "after-action" &&
          "animate-in fade-in duration-fast motion-reduce:animate-none",
        className,
      )}
    >
      <span
        data-slot="inline-alert-glyph"
        className={inlineAlertGlyphVariants({ tone })}
      >
        <Icon name={GLYPH[tone]} size={16} />
      </span>
      <div className="col-start-2 grid min-w-0 gap-1 wrap-anywhere">
        <span data-slot="inline-alert-label" className="sr-only">
          {`${labelFor(tone, m)}: `}
        </span>
        {title !== undefined && title !== null ? (
          <p data-slot="inline-alert-title" className="m-0 text-body-strong">
            {title}
          </p>
        ) : null}
        <div data-slot="inline-alert-body" className="min-w-0">
          {children}
        </div>
        {action ? <Action action={action} /> : null}
      </div>
      {dismissible ? (
        <span data-slot="inline-alert-dismiss" className="col-start-3 flex">
          <IconButton
            aria-label={m.dismissLabel}
            onClick={onDismiss}
            className="size-6 pointer-coarse:size-11"
          >
            <Icon name="close" size={16} />
          </IconButton>
        </span>
      ) : null}
    </div>
  );
}

function Action({ action }: { action: InlineAlertAction }) {
  return (
    <div
      data-slot="inline-alert-action"
      className="mt-1 grid justify-items-start @max-cq-sm/vp:justify-items-stretch"
    >
      {action.href !== undefined ? (
        <Button asChild>
          <a href={action.href} onClick={action.onClick}>
            {action.label}
          </a>
        </Button>
      ) : (
        <Button loading={action.loading} onClick={action.onClick}>
          {action.label}
        </Button>
      )}
    </div>
  );
}
