import { useEffect, useMemo, useRef, useState, type ReactNode } from "react";

import { Button } from "@/components/button";
import { CopyControl } from "@/components/copy-control";
import {
  DropdownMenu,
  DropdownMenuCheckboxItem,
  DropdownMenuContent,
  DropdownMenuTrigger,
} from "@/components/dropdown-menu";
import { Icon } from "@/components/icon";
import { Skeleton } from "@/components/skeleton";
import { Tabs, TabsContent, TabsList, TabsTrigger } from "@/components/tabs";
import { ToggleButton } from "@/components/toggle-button";
import { useControllableState, useMergedRef, warnOnce } from "@/hooks";
import { cn } from "@/lib/utils";

import {
  isHighlighterReady,
  preloadCodeHighlighter,
  tokenizeCode,
  type CodeToken,
} from "./code-block.highlight";
import { useCodeBlockMessages, NBSP } from "./code-block.messages";
import type {
  CodeBlockMessages,
  CodeBlockProps,
  CodeLanguage,
} from "./code-block.types";
import {
  actionsClass,
  bodyClass,
  boxClass,
  codeClass,
  copyButtonClass,
  errorClass,
  headerClass,
  inlineClass,
  labelClass,
  lineClass,
  moreButtonClass,
  noWrapClass,
  numberedLineClass,
  placeholderClass,
  preClass,
  rootClass,
  skeletonClass,
  tabClass,
  tabListClass,
  wrapButtonClass,
  wrapClass,
} from "./code-block.variants";

/** Above this many lines `lineNumbers="auto"` shows numbers. */
export const AUTO_LINE_NUMBERS_ABOVE = 8;
/** A raw Kurra token (prefix and 8 characters) in a snippet that is not `secret` (CDB-04). */
export const KURRA_TOKEN_PATTERN = /kur_[A-Za-z0-9]{8}/;
const GENERIC_HOST = /registry\.example\.com/;
const PLACEHOLDER = /(<[A-Z][A-Z0-9_]*>)/g;
const MAX_TABS = 7;
const MAX_PER_SECTION = 3;
const SKELETON_WIDTHS = [80, 55, 68] as const;

function withPlaceholders(text: string): ReactNode {
  if (!text.includes("<")) return text;
  return text.split(PLACEHOLDER).map((part, i) =>
    i % 2 === 1 ? (
      <span
        key={i}
        data-slot="code-block-placeholder"
        className={placeholderClass}
      >
        {part}
      </span>
    ) : (
      part
    ),
  );
}

function Line({
  text,
  tokens,
  numbered,
}: {
  text: string;
  tokens: CodeToken[] | undefined;
  numbered: boolean;
}) {
  return (
    <span
      data-slot="code-block-line"
      className={cn(lineClass, numbered && numberedLineClass)}
    >
      {tokens
        ? tokens.map((t, i) =>
            t.color && t.color !== "var(--syn-foreground)" ? (
              <span key={i} style={{ color: t.color }}>
                {withPlaceholders(t.content)}
              </span>
            ) : (
              <span key={i}>{withPlaceholders(t.content)}</span>
            ),
          )
        : withPlaceholders(text)}
    </span>
  );
}

// Plain text first at the same height, then the same text as tokens (G-63).
function useTokens(code: string, language: CodeLanguage) {
  const [, bump] = useState(0);
  const ready = isHighlighterReady(language);
  useEffect(() => {
    if (ready) return;
    let live = true;
    void preloadCodeHighlighter(language).then(() => {
      if (live) bump((n) => n + 1);
    });
    return () => {
      live = false;
    };
  }, [language, ready]);
  return useMemo(
    () => (ready ? tokenizeCode(code, language) : null),
    [code, language, ready],
  );
}

type BodyProps = {
  code: string;
  label: string;
  language: CodeLanguage;
  lineNumbers: "auto" | "on" | "off";
  wrap: boolean;
  messages: CodeBlockMessages;
};

function CodeBody({
  code,
  label,
  language,
  lineNumbers,
  wrap,
  messages,
}: BodyProps) {
  const lines = code.split("\n");
  const tokens = useTokens(code, language);
  const aligned = tokens && tokens.length === lines.length ? tokens : null;
  const numbered =
    lineNumbers === "on" ||
    (lineNumbers === "auto" && lines.length > AUTO_LINE_NUMBERS_ABOVE);
  return (
    <div
      role="region"
      tabIndex={0}
      aria-label={messages.regionLabel(label)}
      data-slot="code-block-body"
      data-highlighted={aligned ? "" : undefined}
      className={bodyClass}
    >
      <pre className={cn(preClass, wrap ? wrapClass : noWrapClass)}>
        <code className={codeClass}>
          {lines.map((text, i) => (
            <Line
              key={i}
              text={text}
              tokens={aligned?.[i]}
              numbered={numbered}
            />
          ))}
        </code>
      </pre>
    </div>
  );
}

function Header({
  label,
  code,
  wrap,
  onWrap,
  showWrapToggle,
  showCopy,
  messages,
}: {
  label: string;
  code: string;
  wrap: boolean;
  onWrap: (wrap: boolean) => void;
  showWrapToggle: boolean;
  showCopy: boolean;
  messages: CodeBlockMessages;
}) {
  return (
    <div data-slot="code-block-header" className={headerClass}>
      <span className={labelClass}>{label}</span>
      {showWrapToggle || showCopy ? (
        <span className={actionsClass}>
          {showWrapToggle ? (
            <>
              <ToggleButton
                pressed={wrap}
                onPressedChange={onWrap}
                aria-label={messages.wrapLabel}
                className={wrapButtonClass}
              >
                {messages.wrapShort}
              </ToggleButton>
              <DropdownMenu>
                <DropdownMenuTrigger asChild>
                  <Button
                    variant="ghost"
                    aria-label={messages.moreActionsLabel}
                    className={moreButtonClass}
                  >
                    <Icon name="more" size={16} />
                  </Button>
                </DropdownMenuTrigger>
                <DropdownMenuContent align="end">
                  <DropdownMenuCheckboxItem
                    checked={wrap}
                    onCheckedChange={onWrap}
                  >
                    {messages.wrapLabel}
                  </DropdownMenuCheckboxItem>
                </DropdownMenuContent>
              </DropdownMenu>
            </>
          ) : null}
          {showCopy ? (
            <CopyControl
              variant="labelled"
              buttonVariant="ghost"
              noun={label}
              value={code}
              className={copyButtonClass}
              messages={{ copyLabel: messages.copyLabel }}
            />
          ) : null}
        </span>
      ) : null}
    </div>
  );
}

function LoadingBox() {
  return (
    <>
      <div data-slot="code-block-header" className={headerClass}>
        <span>{NBSP}</span>
      </div>
      <div data-slot="code-block-skeleton" className={skeletonClass}>
        {SKELETON_WIDTHS.map((w) => (
          <Skeleton key={w} style={{ width: `${w}%` }} />
        ))}
      </div>
    </>
  );
}

function useSnippetWarnings(
  code: string,
  secret: boolean,
  root: React.RefObject<HTMLElement | null>,
) {
  useEffect(() => {
    if (GENERIC_HOST.test(code)) {
      warnOnce(
        "code-block:host",
        "A snippet uses the generic host registry.example.com; fill in the tenant's real endpoint (CDB-01).",
      );
    }
    if (!secret && KURRA_TOKEN_PATTERN.test(code)) {
      warnOnce(
        "code-block:token",
        "A snippet holds a raw token; mask it or set `secret` inside the creating dialog (CDB-04).",
      );
    }
  }, [code, secret]);
  useEffect(() => {
    const el = root.current;
    if (!el) return;
    const host = el.parentElement?.closest('[data-slot="code-block"], td, th');
    // A table's row detail spans the whole row: a panel, not a data cell.
    const rowDetail =
      host?.tagName === "TD" &&
      host.parentElement?.matches('[data-slot="table-row-detail"]');
    if (host && !rowDetail) {
      warnOnce(
        "code-block:nested",
        "A code block does not nest inside another code block or a table cell.",
      );
    }
    const section = el.closest("section");
    if (
      section &&
      section.querySelectorAll(
        '[data-slot="code-block"]:not([data-variant="inline"])',
      ).length > MAX_PER_SECTION
    ) {
      warnOnce(
        "code-block:section",
        `At most ${MAX_PER_SECTION} code blocks per page section.`,
      );
    }
  }, [root]);
}

export function CodeBlock(props: CodeBlockProps) {
  const {
    variant = "block",
    messages: overrides,
    secret = false,
    status = "ready",
    error,
    className,
    ref,
    ...rest
  } = props;
  const messages: CodeBlockMessages = {
    ...useCodeBlockMessages(),
    ...overrides,
  };
  const own = useRef<HTMLDivElement>(null);
  const merged = useMergedRef<HTMLDivElement>(own, ref);

  const b = props as Extract<CodeBlockProps, { variant?: "block" }>;
  const t = props as Extract<CodeBlockProps, { variant: "tabbed" }>;
  const tabs = variant === "tabbed" ? t.tabs : undefined;
  const inline = variant === "inline";

  const [wrap, setWrap] = useControllableState<boolean>({
    value: variant === "inline" ? undefined : b.wrap,
    defaultValue: variant === "inline" ? undefined : b.defaultWrap,
    fallback:
      typeof window !== "undefined" &&
      typeof window.matchMedia === "function" &&
      window.matchMedia("(max-width: 640px)").matches,
    // eslint-disable-next-line lingui/no-unlocalized-strings -- name used in a developer warning
    name: "CodeBlock wrap",
    onChange: (next) => {
      if (variant !== "inline") b.onWrapChange?.(next);
    },
  });
  const [tab, setTab] = useControllableState<string | null>({
    value: variant === "tabbed" ? t.value : undefined,
    defaultValue: variant === "tabbed" ? t.defaultValue : undefined,
    fallback: tabs?.[0]?.id ?? null,
    // eslint-disable-next-line lingui/no-unlocalized-strings -- name used in a developer warning
    name: "CodeBlock tab",
    onChange: (next) => {
      if (variant === "tabbed") t.onValueChange?.(next);
    },
  });

  const active = tabs?.find((x) => x.id === tab) ?? tabs?.[0];
  const snippet = inline ? props.code : variant === "tabbed" ? "" : b.code;
  useSnippetWarnings(active ? active.code : (snippet ?? ""), secret, own);
  useEffect(() => {
    if (tabs && tabs.length > MAX_TABS) {
      warnOnce(
        "code-block:tabs",
        `A tabbed code block holds at most ${MAX_TABS} tabs, one per ecosystem (CDB-10).`,
      );
    }
  }, [tabs]);

  const common = {
    "data-slot": "code-block",
    "data-variant": variant,
    "data-loading": status === "loading" ? "" : undefined,
    "data-secret": secret ? "" : undefined,
  } as const;

  if (inline) {
    const {
      code,
      wrap: _w,
      tabs: _t,
      label: _l,
      ...native
    } = rest as typeof rest & {
      code: string;
      wrap?: never;
      tabs?: never;
      label?: never;
    };
    void _w;
    void _t;
    void _l;
    return (
      <code
        {...(native as object)}
        {...common}
        ref={merged as never}
        className={cn(inlineClass, className)}
      >
        {code}
      </code>
    );
  }

  const {
    code: _c,
    label: _label,
    language: _lang,
    lineNumbers = "auto",
    showWrapToggle = true,
    showCopy = true,
    defaultWrap: _dw,
    onWrapChange: _ow,
    wrap: _wrap,
    tabs: _tabs,
    tabsLabel,
    value: _v,
    defaultValue: _dv,
    onValueChange: _ov,
    ...native
  } = rest as Record<string, unknown> & {
    lineNumbers?: "auto" | "on" | "off";
    showWrapToggle?: boolean;
    showCopy?: boolean;
    tabsLabel?: string;
  };
  void [_c, _label, _lang, _dw, _ow, _wrap, _tabs, _v, _dv, _ov];

  const bodyFor = (
    label: string,
    code: string,
    language: CodeLanguage,
  ): ReactNode => (
    <>
      <CodeBody
        code={code}
        label={label}
        language={language}
        lineNumbers={lineNumbers}
        wrap={wrap}
        messages={messages}
      />
      <Header
        label={label}
        code={code}
        wrap={wrap}
        onWrap={setWrap}
        showWrapToggle={showWrapToggle}
        showCopy={showCopy}
        messages={messages}
      />
    </>
  );

  let box: ReactNode;
  if (status === "loading") box = <LoadingBox />;
  else if (status === "error") {
    box = (
      <div data-slot="code-block-error" className={errorClass}>
        <span>{error?.message}</span>
        {error?.onRetry ? (
          <Button variant="secondary" onClick={error.onRetry}>
            {messages.retryLabel}
          </Button>
        ) : null}
      </div>
    );
  } else if (variant === "block") {
    box = bodyFor(b.label, b.code, b.language ?? "text");
  }

  const boxEl = (
    <div
      data-slot="code-block-box"
      data-surface="inset"
      aria-busy={status === "loading" ? true : undefined}
      className={boxClass}
    >
      {variant === "tabbed" && status === "ready" && active ? (
        <TabsContent value={active.id} className="flex flex-col outline-none">
          {bodyFor(active.label, active.code, active.language ?? "text")}
        </TabsContent>
      ) : (
        box
      )}
    </div>
  );

  return (
    <div
      {...(native as object)}
      {...common}
      ref={merged}
      className={cn(rootClass, className)}
    >
      <div data-slot="code-block-inner" className="min-w-0">
        {variant === "tabbed" && tabs ? (
          <Tabs variant="panel" value={active?.id ?? ""} onValueChange={setTab}>
            <TabsList aria-label={tabsLabel ?? ""} className={tabListClass}>
              {tabs.map((x) => (
                <TabsTrigger key={x.id} value={x.id} className={tabClass}>
                  {x.label}
                </TabsTrigger>
              ))}
            </TabsList>
            {boxEl}
          </Tabs>
        ) : (
          boxEl
        )}
      </div>
    </div>
  );
}
