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
import { Table, type TableColumn } from "@/components/table";
import { ToggleButton } from "@/components/toggle-button";
import { useToast } from "@/components/toast";
import { useControllableState, useMergedRef, warnOnce } from "@/hooks";
import { cn } from "@/lib/utils";

import {
  useSettingsInheritanceMessages,
  type SettingsInheritanceMessages,
} from "./settings-inheritance.messages";
import type {
  NavigationBlocker,
  SettingChange,
  SettingDefinition,
  SettingGroup,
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
  comparisonWrap,
  cellRemove,
  cellAdd,
  headerCluster,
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
  override: (setting: SettingDefinition) => void;
  reset: (setting: SettingDefinition) => void;
};
const SihContext = createContext<Ctx | null>(null);

function useSih(): Ctx {
  const ctx = useContext(SihContext);
  if (!ctx)
    throw new Error("SettingsInheritanceGroup needs a SettingsInheritance.");
  return ctx;
}

const savedValue = (state: SettingDefinition["state"]): SettingValue =>
  state.kind === "inherited" ? state.inherited : state.value;

/** Dirty: an override in progress, or an edit that differs from the saved value (SIH-03). */
function isDirty(setting: SettingDefinition, draft: SettingValue | undefined) {
  if (draft === undefined) return false;
  const { state } = setting;
  if (state.kind === "locked") return false;
  return state.kind === "inherited" ? true : draft !== state.value;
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
  const overriding = state.kind === "inherited" && draft !== undefined;
  const organizationValue = inheritedOf(state);

  let inheritance: SettingsRowInheritance = { state: "local" };
  if (tenant && state.kind === "inherited" && draft === undefined) {
    inheritance = {
      state: "inherited",
      onOverride: () => ctx.override(setting),
    };
  } else if (tenant && (state.kind === "overridden" || overriding)) {
    inheritance = {
      state: "overridden",
      inheritedValueLabel: setting.format(state.inherited),
      onReset: () => ctx.reset(setting),
    };
  }

  const locked = tenant && state.kind === "locked";
  const readOnly = locked || inheritance.state === "inherited";
  const chipText = readOnly
    ? locked
      ? m.lockedChip
      : m.inheritedChip
    : inheritance.state === "overridden"
      ? overriding
        ? m.overriddenUnsavedChip
        : m.overriddenChip
      : null;

  return (
    <SettingsRow
      label={setting.label}
      apply="save"
      inheritance={inheritance}
      announceReset={false}
      dirty={dirty && !overriding}
      saving={ctx.resetting.has(setting.id)}
      unavailable={locked ? undefined : ctx.unavailable}
      className={tenant ? reservedChip : undefined}
      data-setting={setting.id}
      data-setting-kind={state.kind}
      scope={
        locked ? (
          <Chip leading={<Icon name="lock" size={12} />} className={chipFit}>
            {m.lockedChip}
          </Chip>
        ) : undefined
      }
      messages={{
        inheritedChipLabel: m.inheritedChip,
        overriddenChipLabel: overriding
          ? m.overriddenUnsavedChip
          : m.overriddenChip,
        overrideLabel: m.overrideAction,
        overrideName: m.overrideActionLabel,
        resetLabel: m.resetAction,
        inheritedReason: m.inheritedReason,
        unsavedLabel: m.unsavedChanges,
      }}
    >
      <SettingsRowLabel />
      <SettingsRowDescription>
        {chipText !== null ? (
          <span className="sr-only">{chipText}. </span>
        ) : null}
        {setting.help}
        {tenant && organizationValue !== undefined ? (
          <span data-slot="settings-inheritance-org-value" className={orgValue}>
            {m.inheritedValueHelp(setting.format(organizationValue))}
          </span>
        ) : null}
        {state.kind === "source" ? (
          <span data-slot="settings-inheritance-applies" className={orgValue}>
            {m.appliesTo(state.tenants.total, state.tenants.overriding)}
          </span>
        ) : null}
      </SettingsRowDescription>
      <SettingsRowControl>
        {(p) =>
          setting.control({
            id: p.id,
            name: setting.id,
            value,
            readOnly: p.readOnly || locked,
            onValueChange: (next) => ctx.setDraft(setting, next),
            "aria-labelledby": labelIdOf(p.id),
            "aria-describedby": p["aria-describedby"],
          })
        }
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
    >
      <PanelHeader>
        <PanelTitle level={2}>{group.title}</PanelTitle>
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

type CompareRow = {
  id: string;
  label: string;
  organization: string;
  tenant: string;
  changed: boolean;
  source: ReactNode;
  /** Inherited, then locked by the organization, then overridden by the tenant. */
  sourceRank: number;
};

function compareRows(
  groups: readonly SettingGroup[],
  m: SettingsInheritanceMessages,
): CompareRow[] {
  return groups.flatMap((g) =>
    g.settings.flatMap((s): CompareRow[] => {
      const { state } = s;
      if (state.kind === "source") return [];
      const org = state.kind === "locked" ? state.value : state.inherited;
      const effective = state.kind === "overridden" ? state.value : org;
      const changed = state.kind === "overridden";
      return [
        {
          id: s.id,
          label: s.label,
          organization: s.format(org),
          tenant: s.format(effective),
          changed,
          sourceRank: changed ? 2 : state.kind === "locked" ? 1 : 0,
          source: changed ? (
            <span className="inline-flex items-center gap-1">
              <Icon name="edit" size={12} />
              {m.sourceTenant}
            </span>
          ) : state.kind === "locked" ? (
            <span className="inline-flex items-center gap-1">
              <Icon name="lock" size={12} />
              {m.lockedChip}
            </span>
          ) : (
            m.sourceOrganization
          ),
        },
      ];
    }),
  );
}

function Comparison({
  groups,
  caption,
  m,
}: {
  groups: readonly SettingGroup[];
  caption: string;
  m: SettingsInheritanceMessages;
}) {
  const rows = useMemo(() => compareRows(groups, m), [groups, m]);
  const columns: TableColumn<CompareRow>[] = [
    {
      id: "setting",
      header: m.columnSetting,
      priority: 1,
      sortable: true,
      sortValue: (r) => r.label,
      cell: (r) => r.label,
    },
    {
      id: "organization",
      header: m.columnOrganization,
      priority: 1,
      sortable: true,
      sortValue: (r) => r.organization,
      cell: (r) => (
        <span className={r.changed ? cellRemove : undefined}>
          {r.changed ? <span aria-hidden="true">- </span> : null}
          {r.organization}
        </span>
      ),
    },
    {
      id: "tenant",
      header: m.columnTenant,
      priority: 1,
      sortable: true,
      sortValue: (r) => r.tenant,
      cell: (r) => (
        <span className={r.changed ? cellAdd : undefined}>
          {r.changed ? <span aria-hidden="true">+ </span> : null}
          {r.tenant}
        </span>
      ),
    },
    {
      id: "source",
      header: m.columnSource,
      priority: 1,
      sortable: true,
      sortValue: (r) => r.sourceRank,
      cell: (r) => r.source,
    },
  ];
  return (
    <div data-slot="settings-inheritance-comparison" className={comparisonWrap}>
      <Table
        caption={caption}
        clientSort
        columns={columns}
        rows={rows}
        getRowLabel={(r) => r.label}
        scroll="self"
      />
    </div>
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
    compare,
    defaultCompare = false,
    onCompareChange,
    groups,
    comparisonCaption,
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
  const [showCompare, setShowCompare] = useControllableState<boolean>({
    value: compare,
    defaultValue: defaultCompare,
    fallback: false,
    onChange: onCompareChange,
    // eslint-disable-next-line lingui/no-unlocalized-strings -- developer-facing name in a console warning
    name: "SettingsInheritance compare",
  });
  const [, rethrow] = useState();
  const proceeded = useRef(false);
  const focusAfter = useRef<string | null>(null);
  const tenant = level.kind === "tenant";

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
        const { state } = setting;
        if (state.kind === "overridden" && value === state.value)
          delete next[setting.id];
        else next[setting.id] = value;
        return next;
      });
    },
    [],
  );

  const override = useCallback((setting: SettingDefinition) => {
    if (setting.state.kind !== "inherited") return;
    const inherited = setting.state.inherited;
    setDrafts((prev) => ({ ...prev, [setting.id]: inherited }));
  }, []);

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
      // An unsaved override is discarded locally: nothing was persisted, so no toast and no Undo.
      if (setting.state.kind === "inherited") {
        dropDraft(id);
        return;
      }
      if (setting.state.kind !== "overridden") return;
      setResetting((prev) => new Set(prev).add(id));
      void (async () => {
        try {
          const result = await onReset(id);
          if (result.ok) {
            dropDraft(id);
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
      override,
      reset,
    }),
    [
      level,
      columnClass,
      drafts,
      resetting,
      m,
      unavailable,
      setDraft,
      override,
      reset,
    ],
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
          {tenant ? (
            <ToggleButton
              pressed={showCompare}
              onPressedChange={setShowCompare}
            >
              {m.compareLabel}
            </ToggleButton>
          ) : null}
        </FormLayoutHeader>
        {groups.map((g) => (
          <SettingsInheritanceGroup key={g.id} group={g} />
        ))}
        {tenant && showCompare ? (
          <Comparison groups={groups} caption={comparisonCaption} m={m} />
        ) : null}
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
