import {
  createContext,
  useCallback,
  useContext,
  useEffect,
  useLayoutEffect,
  useMemo,
  useRef,
  useState,
  type FormEvent,
  type ReactNode,
} from "react";

import { AnchorTarget } from "@/components/anchor-nav";
import { Button } from "@/components/button";
import { Chip } from "@/components/chip-scoped-label";
import {
  FormLayout,
  FormLayoutFooter,
  FormLayoutHeader,
  FormLayoutStatus,
  FormLayoutTitle,
  useFormGuard,
} from "@/components/form-layout";
import { Icon } from "@/components/icon";
import { InlineAlert } from "@/components/inline-alert";
import { Panel, PanelBody, PanelHeader, PanelTitle } from "@/components/panel";
import {
  SettingsRow,
  SettingsRowControl,
  SettingsRowDescription,
  SettingsRowGroup,
  SettingsRowLabel,
  type SettingsRowInheritance,
} from "@/components/settings-row";
import { useToast } from "@/components/toast";
import { useMergedRef, warnOnce } from "@/hooks";
import { cn } from "@/lib/utils";

import {
  useSettingsInheritanceMessages,
  type SettingsInheritanceMessages,
} from "./settings-inheritance.messages";
import type {
  NavigationBlocker,
  SettingChange,
  SettingDefinition,
  SettingsInheritanceGroupProps,
  SettingsInheritanceProps,
  SettingsLevel,
  SettingValue,
} from "./settings-inheritance.types";
import {
  MAX_ROWS_PER_GROUP,
  MAX_SETTING_GROUPS,
} from "./settings-inheritance.define";
import {
  chipFit,
  column,
  fillColumn,
  reservedChip,
  actionBar,
  headerCluster,
  ignoredNote,
  orgMinimum,
  orgValue,
  rootClass,
} from "./settings-inheritance.variants";

type Drafts = Readonly<Record<string, SettingValue>>;

type Ctx = {
  level: SettingsLevel;
  /** The column class: the form's width, or the whole container with `fill`. */
  column: string;
  drafts: Drafts;
  resetting: ReadonlySet<string>;
  messages: SettingsInheritanceMessages;
  unavailable: { reason: ReactNode } | undefined;
  setDraft: (setting: SettingDefinition, value: SettingValue) => void;
  reset: (setting: SettingDefinition) => void;
};

/** Where a tenant row's saved value comes from; null for an organization row. */
type Standing = "follows" | "stricter" | "ignored" | "locked";

function standingOf(setting: SettingDefinition): Standing | null {
  const { state } = setting;
  switch (state.kind) {
    case "source":
      return null;
    case "locked":
      return "locked";
    case "inherited":
      return "follows";
    case "overridden":
      if (state.ignored !== undefined) return "ignored";
      return setting.format(state.value) === setting.format(state.inherited)
        ? "follows"
        : "stricter";
  }
}
const SihContext = createContext<Ctx | null>(null);

function useSih(): Ctx {
  const ctx = useContext(SihContext);
  if (!ctx)
    throw new Error("SettingsInheritanceGroup needs a SettingsInheritance.");
  return ctx;
}

const savedValue = (state: SettingDefinition["state"]): SettingValue =>
  state.kind === "inherited" ? state.inherited : state.value;

/** Dirty: an edit that differs from the saved value (SIH-03). */
function isDirty(setting: SettingDefinition, draft: SettingValue | undefined) {
  if (draft === undefined) return false;
  const { state } = setting;
  if (state.kind === "locked") return false;
  return draft !== savedValue(state);
}

const inheritedOf = (state: SettingDefinition["state"]) =>
  state.kind === "inherited" || state.kind === "overridden"
    ? state.inherited
    : state.kind === "locked"
      ? state.value
      : undefined;

/** The label id the row derives from its control id (settings-row does not export it). */
const labelIdOf = (controlId: string) =>
  controlId.replace(/-control$/, "-label");

function Row({ setting }: { setting: SettingDefinition }) {
  const ctx = useSih();
  const { messages: m, level, drafts } = ctx;
  const { state } = setting;
  const draft = drafts[setting.id];
  const tenant = level.kind === "tenant";
  const dirty = isDirty(setting, draft);
  const value = draft ?? savedValue(state);
  const organizationValue = inheritedOf(state);
  const standing = tenant ? standingOf(setting) : null;

  // A tenant edits a row in place; only a value of its own offers the way back to the organization's minimum.
  const inheritance: SettingsRowInheritance =
    tenant && state.kind === "overridden"
      ? {
          state: "overridden",
          inheritedValueLabel: setting.format(state.inherited),
          onReset: () => ctx.reset(setting),
        }
      : { state: "local" };

  const locked = standing === "locked";
  const chipText =
    standing === "locked"
      ? m.lockedChip
      : standing === "stricter"
        ? m.stricterChip
        : standing === "ignored"
          ? m.ignoredChip
          : state.kind === "overridden"
            ? m.sameChip
            : null;
  const ignored = state.kind === "overridden" ? state.ignored : undefined;

  return (
    <SettingsRow
      label={setting.label}
      apply="save"
      inheritance={inheritance}
      announceReset={false}
      dirty={dirty}
      saving={ctx.resetting.has(setting.id)}
      unavailable={locked ? undefined : ctx.unavailable}
      className={tenant ? reservedChip : undefined}
      data-setting={setting.id}
      data-setting-kind={state.kind}
      data-standing={standing ?? undefined}
      scope={
        locked ? (
          <Chip leading={<Icon name="lock" size={12} />} className={chipFit}>
            {m.lockedChip}
          </Chip>
        ) : undefined
      }
      messages={{
        overriddenChipLabel: chipText ?? m.stricterChip,
        resetLabel: m.resetAction,
        resetTooltip: m.resetTooltip,
        unsavedLabel: m.unsavedChanges,
      }}
    >
      <SettingsRowLabel />
      <SettingsRowDescription>
        {chipText !== null ? (
          <span className="sr-only">{chipText}. </span>
        ) : null}
        {setting.help}
        {state.kind === "source" ? (
          <span data-slot="settings-inheritance-applies" className={orgValue}>
            {m.appliesTo(state.tenants.total, state.tenants.overriding)}
          </span>
        ) : null}
      </SettingsRowDescription>
      <SettingsRowControl>
        {(p) => {
          // The organization's minimum sits with the value it bounds, not in the description of the policy.
          const minimum = tenant && organizationValue !== undefined && !locked;
          const notes = [
            minimum ? `${p.id}-minimum` : null,
            ignored !== undefined ? `${p.id}-ignored` : null,
          ].filter((id) => id !== null);
          return (
            <>
              {setting.control({
                id: p.id,
                name: setting.id,
                value,
                readOnly: p.readOnly || locked || ctx.unavailable !== undefined,
                onValueChange: (next) => ctx.setDraft(setting, next),
                "aria-labelledby": labelIdOf(p.id),
                "aria-describedby": [p["aria-describedby"], ...notes].join(" "),
              })}
              {minimum ? (
                <span
                  id={`${p.id}-minimum`}
                  data-slot="settings-inheritance-org-value"
                  className={orgMinimum}
                >
                  <Icon name="section-organization" size={16} />
                  {(setting.baseline ?? m.baselineHelp)(
                    setting.format(organizationValue),
                  )}
                </span>
              ) : null}
              {ignored !== undefined ? (
                <span
                  id={`${p.id}-ignored`}
                  data-slot="settings-inheritance-ignored"
                  className={ignoredNote}
                >
                  <Icon name="warning" size={16} />
                  {m.ignoredHelp(
                    setting.format(ignored),
                    setting.format(value),
                  )}
                </span>
              ) : null}
            </>
          );
        }}
      </SettingsRowControl>
    </SettingsRow>
  );
}

/** One Panel of rows (SIH-10: at most 8 rows, no nested Panels). */
export function SettingsInheritanceGroup({
  group,
}: SettingsInheritanceGroupProps) {
  const ctx = useContext(SihContext);
  return (
    <Panel
      variant="flush"
      data-slot="settings-inheritance-group"
      className={ctx?.column ?? column}
      {...(group.anchorId ? { "aria-labelledby": group.anchorId } : {})}
    >
      <PanelHeader>
        {group.anchorId ? (
          <PanelTitle level={2} asChild>
            <AnchorTarget id={group.anchorId}>{group.title}</AnchorTarget>
          </PanelTitle>
        ) : (
          <PanelTitle level={2}>{group.title}</PanelTitle>
        )}
      </PanelHeader>
      <PanelBody>
        <SettingsRowGroup apply="save">
          {group.settings.map((setting) => (
            <Row key={setting.id} setting={setting} />
          ))}
        </SettingsRowGroup>
      </PanelBody>
    </Panel>
  );
}

/** Opens the inline guard when the router blocks a navigation while dirty (R-28). */
function GuardBridge({
  dirty,
  blocker,
  proceeded,
}: {
  dirty: boolean;
  blocker: NavigationBlocker | undefined;
  proceeded: { current: boolean };
}) {
  const guard = useFormGuard();
  const opened = useRef(false);
  const wasGuarding = useRef(false);
  const blockedState = blocker?.state;
  useEffect(() => {
    if (blockedState !== "blocked") {
      opened.current = false;
      return;
    }
    if (opened.current) return;
    opened.current = true;
    proceeded.current = false;
    if (dirty) guard.requestCancel();
    else blocker?.proceed?.();
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [blockedState]);
  useEffect(() => {
    if (wasGuarding.current && !guard.guarding && !proceeded.current) {
      blocker?.reset?.();
    }
    wasGuarding.current = guard.guarding;
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [guard.guarding]);
  return null;
}

export function SettingsInheritance(props: SettingsInheritanceProps) {
  const {
    level,
    title,
    titleLevel = 1,
    groups,
    onSave,
    onReset,
    navigationBlocker,
    unavailable,
    onError,
    messages,
    fill = false,
    className,
    ref,
    ...rest
  } = props;
  const defaultMessages = useSettingsInheritanceMessages();
  const m = useMemo(
    () => ({ ...defaultMessages, ...messages }),
    [defaultMessages, messages],
  );
  const toast = useToast();
  const formRef = useRef<HTMLFormElement | null>(null);
  const merged = useMergedRef<HTMLFormElement>(formRef, ref);
  const [drafts, setDrafts] = useState<Drafts>({});
  const [resetting, setResetting] = useState<ReadonlySet<string>>(new Set());
  const [saving, setSaving] = useState(false);
  const [saveError, setSaveError] = useState<ReactNode>(null);
  const [, rethrow] = useState();
  const proceeded = useRef(false);
  const focusAfter = useRef<string | null>(null);
  const focusControl = useRef<string | null>(null);
  const settings = useMemo(() => groups.flatMap((g) => g.settings), [groups]);
  const changes = useMemo<SettingChange[]>(
    () =>
      settings.flatMap((s) => {
        const value = drafts[s.id];
        return value !== undefined && isDirty(s, value)
          ? [{ id: s.id, value }]
          : [];
      }),
    [settings, drafts],
  );
  const dirty = changes.length > 0;

  // The root element carries its own slot (FormLayout writes `form-layout`; the attribute is not managed after mount).
  useLayoutEffect(() => {
    formRef.current?.setAttribute("data-slot", "settings-inheritance");
  });

  useEffect(() => {
    if (
      groups.length > MAX_SETTING_GROUPS ||
      groups.some((g) => g.settings.length > MAX_ROWS_PER_GROUP)
    ) {
      warnOnce(
        "settings-inheritance-size",
        `Group settings in at most ${MAX_SETTING_GROUPS} Panels of ${MAX_ROWS_PER_GROUP} rows or fewer (SIH-10).`,
      );
    }
  }, [groups]);

  const fail = useCallback(
    (error: unknown) => {
      if (onError) onError(error);
      else
        rethrow(() => {
          throw error;
        });
    },
    [onError],
  );

  const setDraft = useCallback(
    (setting: SettingDefinition, value: SettingValue) => {
      setDrafts((prev) => {
        const next = { ...prev };
        if (value === savedValue(setting.state)) delete next[setting.id];
        else next[setting.id] = value;
        return next;
      });
    },
    [],
  );

  const dropDraft = useCallback((id: string) => {
    setDrafts((prev) => {
      if (!(id in prev)) return prev;
      const next = { ...prev };
      delete next[id];
      return next;
    });
  }, []);

  const reset = useCallback(
    (setting: SettingDefinition) => {
      const { id } = setting;
      if (setting.state.kind !== "overridden") return;
      setResetting((prev) => new Set(prev).add(id));
      void (async () => {
        try {
          const result = await onReset(id);
          if (result.ok) {
            dropDraft(id);
            focusControl.current = id;
            toast.success(m.resetToast(setting.label), {
              action: { label: m.undoLabel, onSelect: result.undo },
            });
          } else {
            toast.error(result.error);
          }
        } catch (error) {
          fail(error);
        } finally {
          setResetting((prev) => {
            const next = new Set(prev);
            next.delete(id);
            return next;
          });
        }
      })();
    },
    [dropDraft, fail, m, onReset, toast],
  );

  // After a reset the row's button is gone: focus goes to its control.
  useEffect(() => {
    const id = focusControl.current;
    if (id === null) return;
    const row = formRef.current?.querySelector(`[data-setting="${id}"]`);
    // Until the saved state arrives the row is still overridden, with its button.
    if (!row || row.getAttribute("data-setting-kind") === "overridden") return;
    focusControl.current = null;
    row
      .querySelector<HTMLElement>(
        '[data-slot="settings-row-control"] :is(input, button, [role="switch"], [role="radio"], [tabindex="0"])',
      )
      ?.focus();
  });

  // After Save or Discard the bar hides: focus goes to the first changed row's action.
  useEffect(() => {
    const id = focusAfter.current;
    if (id === null || dirty || saving) return;
    focusAfter.current = null;
    const row = formRef.current?.querySelector(`[data-setting="${id}"]`);
    const buttons = row?.querySelectorAll<HTMLElement>(
      '[data-slot="settings-row-controls"] [data-slot="button"]',
    );
    (buttons && buttons.length > 0
      ? buttons[buttons.length - 1]
      : null
    )?.focus();
  });

  const save = async (event: FormEvent<HTMLFormElement>) => {
    event.preventDefault();
    if (!dirty || saving) return;
    setSaving(true);
    setSaveError(null);
    try {
      const result = await onSave(changes);
      if (result.ok) {
        focusAfter.current = changes[0]?.id ?? null;
        setDrafts({});
      } else {
        setSaveError(result.error);
      }
    } catch (error) {
      fail(error);
    } finally {
      setSaving(false);
    }
  };

  const discard = () => {
    focusAfter.current = changes[0]?.id ?? null;
    setDrafts({});
    setSaveError(null);
  };

  const columnClass = fill ? fillColumn : column;
  const value = useMemo<Ctx>(
    () => ({
      level,
      column: columnClass,
      drafts,
      resetting,
      messages: m,
      unavailable,
      setDraft,
      reset,
    }),
    [level, columnClass, drafts, resetting, m, unavailable, setDraft, reset],
  );

  const scope = level.kind === "tenant" ? level.tenant : level.organization;

  return (
    <SihContext value={value}>
      <FormLayout
        {...rest}
        ref={merged}
        scoped={false}
        guard="inline"
        dirty={dirty}
        data-variant={level.kind}
        data-draft-form=""
        onSubmit={save}
        onCancel={() => {
          proceeded.current = true;
          setDrafts({});
          setSaveError(null);
          navigationBlocker?.proceed?.();
        }}
        className={cn(rootClass, className)}
      >
        <GuardBridge
          dirty={dirty}
          blocker={navigationBlocker}
          proceeded={proceeded}
        />
        <FormLayoutHeader className={columnClass}>
          <div className={headerCluster}>
            <FormLayoutTitle level={titleLevel}>{title}</FormLayoutTitle>
            <Chip mono data-slot="settings-inheritance-scope">
              {scope}
            </Chip>
          </div>
        </FormLayoutHeader>
        {groups.map((g) => (
          <SettingsInheritanceGroup key={g.id} group={g} />
        ))}
        {saveError !== null && dirty ? (
          <InlineAlert
            tone="error"
            data-slot="settings-inheritance-error"
            className={columnClass}
          >
            {saveError}
          </InlineAlert>
        ) : null}
        {dirty ? (
          <FormLayoutFooter sticky className={cn(columnClass, actionBar)}>
            <FormLayoutStatus>
              <Icon name="edit" size={16} />
              {m.unsavedChanges}
            </FormLayoutStatus>
            <Button onClick={discard}>{m.discardLabel}</Button>
            <Button type="submit" variant="primary" loading={saving}>
              {m.saveLabel}
            </Button>
          </FormLayoutFooter>
        ) : null}
      </FormLayout>
    </SihContext>
  );
}
