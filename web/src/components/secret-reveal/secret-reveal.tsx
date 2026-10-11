import {
  useCallback,
  useEffect,
  useId,
  useMemo,
  useRef,
  useState,
} from "react";

import { Button } from "@/components/button";
import { Checkbox } from "@/components/checkbox";
import {
  DescriptionList,
  DescriptionListItem,
} from "@/components/description-list";
import { Chip } from "@/components/chip-scoped-label";
import { CodeBlock, type CodeLanguage } from "@/components/code-block";
import { CopyControl, SecretCopyScope } from "@/components/copy-control";
import {
  Dialog,
  DialogBody,
  DialogContent,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/dialog";
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuTrigger,
} from "@/components/dropdown-menu";
import { Icon } from "@/components/icon";
import { InlineAlert } from "@/components/inline-alert";
import {
  partitionTabs,
  Tabs,
  TabsContent,
  TabsList,
  TabsTrigger,
} from "@/components/tabs";
import { Tooltip, TooltipContent, TooltipTrigger } from "@/components/tooltip";
import { useControllableState, useMergedRef } from "@/hooks";
import { cn } from "@/lib/utils";

import { useSecretRevealMessages } from "./secret-reveal.messages";
import {
  MASK_LENGTH,
  MAX_VISIBLE_SNIPPET_TABS,
  REVEAL_TIMEOUT_MS,
  type SecretRevealDialogProps,
  type SecretRevealDismissGuard,
  type SecretRevealKind,
  type SecretRevealMessages,
  type SecretRevealStepProps,
  type SecretSnippet,
} from "./secret-reveal.types";
import {
  buttonsClass,
  codeClass,
  fieldClass,
  fieldLabelClass,
  helpClass,
  iconOnlyClass,
  inputClass,
  metaClass,
  prefixClass,
  reasonClass,
  rowClass,
  snippetNoteClass,
  snippetPaneClass,
  snippetsClass,
  stepClass,
  tabStripClass,
  valueClass,
} from "./secret-reveal.variants";

const LANGUAGES = new Set<string>([
  "shell",
  "ini",
  "toml",
  "xml",
  "json",
  "yaml",
  "hcl",
]);
const language = (value: string): CodeLanguage =>
  LANGUAGES.has(value) ? (value as CodeLanguage) : "text";
const DOTS = " " + "●".repeat(MASK_LENGTH);

/** The first sentence reads as the lead (specimen `<b>`). */
function Notice({ text }: { text: string }) {
  const at = text.indexOf(". ");
  if (at < 0) return <>{text}</>;
  return (
    <>
      <b className="font-semibold">{text.slice(0, at + 1)}</b>
      {text.slice(at + 1)}
    </>
  );
}

type SnippetsProps = {
  snippets: readonly SecretSnippet[];
  msg: SecretRevealMessages;
};

function Snippets({ snippets, msg }: SnippetsProps) {
  const [active, setActive] = useState(snippets[0]?.ecosystem ?? "");
  const current = snippets.some((s) => s.ecosystem === active)
    ? active
    : (snippets[0]?.ecosystem ?? "");
  const ids = snippets.map((s) => s.ecosystem);
  const hidden = Math.max(0, ids.length - MAX_VISIBLE_SNIPPET_TABS);
  const { visible, overflow } = partitionTabs(ids, current, hidden);
  const byId = new Map(snippets.map((s) => [s.ecosystem, s]));
  const shown = byId.get(current) ?? snippets[0];
  if (!shown) return null;
  return (
    <div data-slot="secret-reveal-snippets" className={snippetsClass}>
      <Tabs variant="panel" value={current} onValueChange={setActive}>
        <TabsList aria-label={msg.snippetsLabel} className={tabStripClass}>
          {visible.map((id) => (
            <TabsTrigger key={id} value={id}>
              {byId.get(id)!.label}
            </TabsTrigger>
          ))}
          {overflow.length > 0 ? (
            <DropdownMenu>
              <DropdownMenuTrigger asChild>
                <Button
                  variant="ghost"
                  trailing="chevron"
                  role="tab"
                  aria-selected={false}
                  className="self-center"
                >
                  {msg.moreLabel}
                </Button>
              </DropdownMenuTrigger>
              <DropdownMenuContent align="end">
                {overflow.map((id) => (
                  <DropdownMenuItem key={id} onSelect={() => setActive(id)}>
                    {byId.get(id)!.label}
                  </DropdownMenuItem>
                ))}
              </DropdownMenuContent>
            </DropdownMenu>
          ) : null}
        </TabsList>
        {snippets.map((s) => (
          <TabsContent
            key={s.ecosystem}
            value={s.ecosystem}
            className={snippetPaneClass}
          >
            <p className={snippetNoteClass}>{msg.snippetNote}</p>
            <CodeBlock
              label={s.label}
              code={s.code}
              language={language(s.language)}
              showWrapToggle={false}
              lineNumbers="off"
              className={codeClass}
              messages={{ copyLabel: () => msg.copySnippetLabel }}
            />
          </TabsContent>
        ))}
      </Tabs>
    </div>
  );
}

/** The last step of a create or rotate flow: the secret, shown once (OSR-01 to OSR-10). */
export function SecretRevealStep(props: SecretRevealStepProps) {
  const {
    kind,
    title,
    prefix,
    meta,
    metaLabels,
    hideClipboardReminder,
    tenant,
    secret: secretProp,
    snippets: snippetsProp,
    onDownload,
    onDone,
    onCleared,
    dismissGuard,
    onAcknowledgedChange,
    onError,
    messages,
    className,
    ref,
    ...rest
  } = props as SecretRevealStepProps & {
    snippets?: readonly SecretSnippet[];
    onDownload?: () => void | Promise<void>;
  };
  const msg = { ...useSecretRevealMessages(), ...messages };
  const uid = useId();
  const titleId = `${uid}-title`;
  const reasonId = `${uid}-reason`;
  const warnId = `${uid}-warning`;

  const rootRef = useRef<HTMLDivElement>(null);
  const mergedRef = useMergedRef<HTMLDivElement>(rootRef, ref);
  const copyRef = useRef<HTMLButtonElement>(null);
  const inputRef = useRef<HTMLInputElement>(null);
  const checkboxRef = useRef<HTMLButtonElement>(null);

  const [revealed, setRevealed] = useState(false);
  const [acknowledged, setAcknowledged] = useState(false);
  const [warned, setWarned] = useState(false);
  const [downloaded, setDownloaded] = useState(false);

  const secret = secretProp || undefined;
  const showField = kind !== "upstream-credential" || secretProp !== undefined;
  const gated = showField;
  const canFinish = !gated || acknowledged;

  const latest = useRef({ canFinish, onCleared, onDone, onAcknowledgedChange });
  latest.current = { canFinish, onCleared, onDone, onAcknowledgedChange };
  const clearedRef = useRef(false);

  // OSR-07: a value the caller drops is gone; the step tells it on unmount and when the value changes.
  useEffect(() => {
    clearedRef.current = false;
    return () => {
      if (clearedRef.current) return;
      clearedRef.current = true;
      latest.current.onCleared();
    };
  }, [secretProp]);

  // OSR-07: re-mask after 60 seconds or when the page is hidden.
  useEffect(() => {
    if (!revealed) return;
    const timer = setTimeout(() => setRevealed(false), REVEAL_TIMEOUT_MS);
    const onVisibility = () => {
      if (document.visibilityState === "hidden") setRevealed(false);
    };
    document.addEventListener("visibilitychange", onVisibility);
    return () => {
      clearTimeout(timer);
      document.removeEventListener("visibilitychange", onVisibility);
    };
  }, [revealed]);

  // OSR-06: the dialog asks before it closes; an unacknowledged secret answers with the checkbox and a warning.
  const blocks = useCallback(() => {
    if (latest.current.canFinish) return false;
    setWarned(true);
    checkboxRef.current?.focus();
    return true;
  }, []);
  const register = dismissGuard.register;
  useEffect(() => register(blocks), [register, blocks]);

  // Swapped into a live dialog: focus Copy (9.3).
  useEffect(() => {
    const root = rootRef.current;
    if (!root?.closest('[data-slot="dialog-content"][data-state]')) return;
    if (!root.contains(document.activeElement)) copyRef.current?.focus();
  }, []);

  const visibleSnippets = useMemo(() => {
    const list = snippetsProp ?? [];
    if (!secret) return list;
    const clean = list.filter((s) => !s.code.includes(secret));
    if (clean.length !== list.length && import.meta.env.DEV) {
      console.error(
        "[kurra] A secret-reveal snippet contains the secret and was omitted; snippets reference $KURRA_TOKEN (OSR-04).",
      );
    }
    return clean;
  }, [snippetsProp, secret]);

  const finish = () => {
    if (!latest.current.canFinish) return;
    setRevealed(false);
    clearedRef.current = true;
    onCleared();
    onDone();
  };

  const rest_ = secret
    ? secret.startsWith(prefix)
      ? secret.slice(prefix.length)
      : secret
    : "";
  const noun = msg.noun(kind);
  const fieldLabel = msg.fieldLabel(kind);
  const toggleName = revealed ? msg.hideName(kind) : msg.revealName(kind);
  const reason = msg.doneUnavailableReason(kind);

  const handleAcknowledge = (next: boolean) => {
    setAcknowledged(next);
    if (next) setWarned(false);
    onAcknowledgedChange?.(next);
  };

  const noticeKind: SecretRevealKind = kind;

  return (
    <div
      {...rest}
      ref={mergedRef}
      role="group"
      aria-labelledby={titleId}
      data-slot="secret-reveal"
      data-variant={kind}
      className={cn(stepClass, className)}
    >
      <DialogHeader scope={tenant}>
        <DialogTitle>
          <span id={titleId}>{title}</span>
        </DialogTitle>
      </DialogHeader>
      <DialogBody>
        {showField ? (
          <InlineAlert tone="warning">
            <Notice text={msg.oneTimeNotice(noticeKind)} />
          </InlineAlert>
        ) : (
          <InlineAlert tone="success">{msg.storedConfirmation}</InlineAlert>
        )}
        {showField ? (
          <div className={fieldClass}>
            <span className={fieldLabelClass}>{fieldLabel}</span>
            <div className={rowClass}>
              <div
                data-slot="secret-reveal-secret"
                data-secret=""
                className={valueClass}
              >
                <span className={prefixClass}>{prefix}</span>
                <input
                  ref={inputRef}
                  readOnly
                  tabIndex={-1}
                  value={revealed ? rest_ : ""}
                  placeholder={revealed ? undefined : DOTS}
                  aria-label={revealed ? fieldLabel : msg.fieldMaskedName(kind)}
                  autoComplete="off"
                  autoCapitalize="none"
                  autoCorrect="off"
                  spellCheck={false}
                  data-1p-ignore=""
                  data-lpignore="true"
                  data-bwignore="true"
                  data-form-type="other"
                  className={inputClass}
                />
              </div>
              <div className={buttonsClass}>
                <SecretCopyScope>
                  <CopyControl
                    secret
                    variant="labelled"
                    noun={noun}
                    ref={copyRef}
                    valueRef={inputRef}
                    value={secret ? () => secret : null}
                    className={iconOnlyClass}
                    messages={{
                      copyShort: msg.copyLabel,
                      copyLabel: () => msg.copyName(kind),
                      copiedAnnouncement: () => msg.copiedAnnouncement(kind),
                      failedAnnouncement: () => msg.copyFailed,
                      failedText: () => msg.copyFailed,
                    }}
                  />
                </SecretCopyScope>
                <Tooltip kind="explanation">
                  <TooltipTrigger>
                    <Button
                      aria-pressed={revealed}
                      aria-label={toggleName}
                      leading={
                        <Icon name={revealed ? "eye-off" : "eye"} size={16} />
                      }
                      className={iconOnlyClass}
                      onClick={() => setRevealed((on) => !on)}
                    >
                      <span className="inline-grid *:col-start-1 *:row-start-1">
                        <span className={cn(revealed && "invisible")}>
                          {msg.revealLabel}
                        </span>
                        <span className={cn(!revealed && "invisible")}>
                          {msg.hideLabel}
                        </span>
                      </span>
                    </Button>
                  </TooltipTrigger>
                  <TooltipContent>{toggleName}</TooltipContent>
                </Tooltip>
                {kind === "signing-key" && onDownload ? (
                  <Button
                    unavailable={
                      downloaded ? { reason: msg.downloadedReason } : undefined
                    }
                    onError={onError}
                    onClick={async () => {
                      await onDownload();
                      setDownloaded(true);
                    }}
                  >
                    {msg.downloadLabel}
                  </Button>
                ) : null}
              </div>
            </div>
            {secret && !hideClipboardReminder ? (
              <p className={helpClass}>{msg.clipboardReminder}</p>
            ) : null}
          </div>
        ) : null}
        {metaLabels ? (
          <DescriptionList variant="inline" density="compact">
            <DescriptionListItem term={metaLabels.name} mono>
              {meta.name}
            </DescriptionListItem>
            <DescriptionListItem term={metaLabels.scope}>
              {meta.scope}
            </DescriptionListItem>
            <DescriptionListItem term={metaLabels.expiry}>
              {meta.expiry}
            </DescriptionListItem>
          </DescriptionList>
        ) : (
          <div className={metaClass}>
            <Chip mono>{meta.name}</Chip>
            <Chip mono>{meta.scope}</Chip>
            <Chip>{meta.expiry}</Chip>
          </div>
        )}
        {kind === "token" && visibleSnippets.length > 0 ? (
          <Snippets snippets={visibleSnippets} msg={msg} />
        ) : null}
        {gated ? (
          <div data-slot="secret-reveal-acknowledge" className="grid gap-2">
            <Checkbox
              ref={checkboxRef}
              checked={acknowledged}
              onCheckedChange={handleAcknowledge}
              aria-describedby={warned ? warnId : undefined}
            >
              {msg.acknowledgeLabel(kind)}
            </Checkbox>
            {warned ? (
              <InlineAlert id={warnId} tone="warning" insertion="after-action">
                {msg.dismissWarning(kind)}
              </InlineAlert>
            ) : null}
          </div>
        ) : null}
      </DialogBody>
      <DialogFooter>
        <span
          id={reasonId}
          className={cn(reasonClass, canFinish && "invisible")}
        >
          <Icon name="lock" size={16} />
          {reason}
        </span>
        <Button
          variant="primary"
          aria-describedby={canFinish ? undefined : reasonId}
          unavailable={canFinish ? undefined : { reason }}
          onClick={finish}
        >
          {msg.doneLabel}
        </Button>
      </DialogFooter>
    </div>
  );
}

/** A dialog that hosts the step on its own (create-edit-form hosts it through `next` instead). */
export function SecretRevealDialog(props: SecretRevealDialogProps) {
  const { open, defaultOpen, onOpenChange, onDone, ...step } = props;
  const [isOpen, setOpen] = useControllableState<boolean>({
    value: open,
    defaultValue: defaultOpen,
    fallback: false,
    onChange: onOpenChange,
    // eslint-disable-next-line lingui/no-unlocalized-strings -- developer-facing name in a console warning
    name: "SecretRevealDialog open",
  });
  const blocking = useRef<(() => boolean) | null>(null);
  const guard = useMemo<SecretRevealDismissGuard>(
    () => ({
      register: (fn) => {
        blocking.current = fn;
        return () => {
          if (blocking.current === fn) blocking.current = null;
        };
      },
    }),
    [],
  );
  const request = (next: boolean) => {
    if (!next) {
      if (blocking.current?.()) return;
      onDone();
    }
    setOpen(next);
  };
  const contentRef = useRef<HTMLDivElement>(null);
  return (
    <Dialog open={isOpen} onOpenChange={request}>
      <DialogContent
        ref={contentRef}
        size="lg"
        onEscapeKeyDown={(event) => {
          if (blocking.current?.()) event.preventDefault();
        }}
        onPointerDownOutside={(event) => {
          if (blocking.current?.()) event.preventDefault();
        }}
        onOpenAutoFocus={(event) => {
          const copy = contentRef.current?.querySelector<HTMLElement>(
            '[data-slot="copy-control"]',
          );
          if (!copy) return;
          event.preventDefault();
          copy.focus({ preventScroll: true });
        }}
      >
        <SecretRevealStep
          {...(step as SecretRevealStepProps)}
          dismissGuard={guard}
          onDone={() => {
            onDone();
            setOpen(false);
          }}
        />
      </DialogContent>
    </Dialog>
  );
}
