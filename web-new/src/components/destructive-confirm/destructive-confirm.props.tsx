import type { ReactNode } from "react";

import { Chip } from "@/components/chip-scoped-label";
import { Icon } from "@/components/icon";
import { InlineAlert } from "@/components/inline-alert";
import { Link } from "@/components/link";
import { cn } from "@/lib/utils";

import { requiresTypedName } from "./destructive-confirm.logic";
import { useDestructiveConfirmMessages } from "./destructive-confirm.messages";
import type { DestructiveConfirmProps } from "./destructive-confirm.types";
import {
  effectGlyphClass,
  effectLineClass,
  confirmOnTopClass,
  effectListClass,
  sizeClass,
} from "./destructive-confirm.variants";

/** The `confirm-dialog` props this pattern derives from its own props (mode, copy, effect lines). */
export function useDestructiveDialogProps(
  props: Pick<
    DestructiveConfirmProps,
    | "verb"
    | "objectType"
    | "objectName"
    | "scope"
    | "description"
    | "effects"
    | "safeAlternative"
    | "impact"
    | "forceTyped"
    | "confirmPhrase"
    | "messages"
  >,
  extra: { error?: ReactNode; onSafeAlternative?: () => void } = {},
) {
  const m = { ...useDestructiveConfirmMessages(), ...props.messages };
  const typed = props.forceTyped === true || requiresTypedName(props.impact);
  const phrase = props.confirmPhrase ?? props.objectName;
  const alternative = props.safeAlternative;
  return {
    "data-variant": typed ? "typed" : "click",
    title: m.title(props.verb, props.objectType, props.objectName),
    scope:
      typeof props.scope === "string" ? (
        <Chip>{props.scope}</Chip>
      ) : (
        props.scope
      ),
    effect: (
      <>
        {props.description}
        {alternative ? (
          <>
            {" "}
            <Link
              href="#"
              onClick={(event) => {
                event.preventDefault();
                extra.onSafeAlternative?.();
              }}
            >
              {alternative.label}
            </Link>
          </>
        ) : null}
      </>
    ),
    consequences: props.effects.map((effect) => (
      <span key={effect.id} className={effectLineClass}>
        <span aria-hidden="true" className={effectGlyphClass}>
          <Icon name="warning" size={16} />
        </span>
        <span className="min-w-0">{effect.text}</span>
      </span>
    )),
    confirmLabel: m.confirmLabel(props.verb, props.objectType),
    target: { kind: "single" as const, name: phrase },
    // Neutral impact: the mode is decided here (DCF-03), `typed` only ever tightens it.
    impact: { tenantCount: 1, cachedItemCount: 0, credentialLastUsedAt: null },
    typed: typed ? ("always" as const) : ("auto" as const),
    error: extra.error ? (
      <InlineAlert tone="error" insertion="after-action">
        {extra.error}
      </InlineAlert>
    ) : undefined,
    messages: {
      cancelLabel: m.cancelLabel,
      typedLabel: m.typedLabel,
      mismatchHelper: m.typedHint,
      matchStatus: m.nameMatches,
    },
    className: cn(
      effectListClass,
      confirmOnTopClass,
      sizeClass[typed ? "typed" : "click"],
    ),
  };
}
