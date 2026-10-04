import { useEffect, useMemo, useRef, useState, type ReactNode } from "react";

import { Drawer, DrawerContent } from "@/components/drawer";
import { Link } from "@/components/link";
import { useShortcut } from "@/components/keyboard-shortcut-sheet";
import { useToast } from "@/components/toast";
import {
  useAnnounce,
  useContainerWidth,
  useControllableState,
  useMergedRef,
  warnOnce,
} from "@/hooks";
import { cn } from "@/lib/utils";

import { GovernanceDetail } from "./governance-detail";
import { GovernanceQueue } from "./governance-queue";
import {
  GovernanceContext,
  type Alert,
  type Internal,
} from "./governance-review.context";
import { REGISTRY_ID, isValidReason } from "./governance-review.logic";
import { useGovernanceReviewMessages } from "./governance-review.messages";
import {
  MIN_REASON_LENGTH,
  UNDO_WINDOW_MS,
  type GovernanceDecision,
  type GovernanceItem,
  type GovernanceOutcome,
  type GovernanceReviewProps,
  type GovernanceVariant,
} from "./governance-review.types";

const SPLIT_FROM = 1280;
const DRAWER_FROM = 720;
const FOCUS_WINDOW_MS = 1000;

type Draft = {
  reason: string;
  staged: GovernanceDecision | null;
  touched: boolean;
};
const EMPTY_DRAFT: Draft = { reason: "", staged: null, touched: false };
type FocusTarget = "heading" | "queue-heading" | { row: string };
type Last = {
  item: GovernanceItem;
  decision: GovernanceDecision;
  outcome: Extract<GovernanceOutcome, { ok: true }>;
  dismiss: () => void;
  timer: ReturnType<typeof setTimeout>;
};

const escape = (id: string) =>
  typeof CSS !== "undefined" && CSS.escape ? CSS.escape(id) : id;

/** Decide a Quarantined version with evidence, a diff and a required reason (GVR-01 to GVR-11). */
export function GovernanceReview<TItem extends GovernanceItem>(
  props: GovernanceReviewProps<TItem>,
): ReactNode {
  const {
    variant: variantProp,
    value,
    defaultValue,
    onValueChange,
    items,
    onDecide,
    onOpenItem,
    onShowShortcuts,
    onConflict,
    onUndone,
    onError,
    unavailable,
    queueFilter,
    lastReviewed,
    renderEvidence,
    renderDiff,
    messages,
    status,
    error,
    className,
    ref,
    ...rest
  } = props;
  const defaults = useGovernanceReviewMessages();
  const m = useMemo(() => ({ ...defaults, ...messages }), [defaults, messages]);
  const announce = useAnnounce();
  const toast = useToast();
  const { ref: widthRef, width } = useContainerWidth("x-governance-review");
  const derived: GovernanceVariant =
    width === null || width >= SPLIT_FROM
      ? "split"
      : width >= DRAWER_FROM
        ? "drawer"
        : "page";
  const variant = variantProp ?? derived;

  const rootRef = useRef<HTMLDivElement | null>(null);
  const mergedRef = useMergedRef<HTMLDivElement>(rootRef, ref);
  const headingRef = useRef<HTMLHeadingElement | null>(null);
  const queueHeadingRef = useRef<HTMLHeadingElement | null>(null);
  const reasonRef = useRef<HTMLTextAreaElement | null>(null);

  const [decided, setDecided] = useState<ReadonlySet<string>>(new Set());
  const visible = useMemo(
    () => items.filter((i) => !decided.has(i.id)),
    [items, decided],
  );
  const [selectedState, setSelected] = useControllableState<string | null>({
    value,
    defaultValue,
    fallback: null,
    onChange: onValueChange,
    // eslint-disable-next-line lingui/no-unlocalized-strings -- name used in a developer warning
    name: "GovernanceReview value",
  });
  const explicit = useRef((value ?? defaultValue ?? null) !== null).current;
  const selectedId =
    selectedState !== null && visible.some((i) => i.id === selectedState)
      ? selectedState
      : value === undefined
        ? (visible[0]?.id ?? null)
        : null;
  const item = visible.find((i) => i.id === selectedId) ?? null;

  const [openRaw, setOpenRaw] = useState<boolean | null>(null);
  const detailOpen =
    variant === "split"
      ? true
      : variant === "drawer"
        ? openRaw === true
        : (openRaw ?? explicit);
  const detailVisible = item !== null && detailOpen;
  const queueVisible = !(variant === "page" && detailOpen && item !== null);

  const [drafts, setDrafts] = useState<Readonly<Record<string, Draft>>>({});
  const draft = (item && drafts[item.id]) || EMPTY_DRAFT;
  const patchDraft = (id: string, patch: Partial<Draft>) =>
    setDrafts((prev) => ({
      ...prev,
      [id]: { ...(prev[id] ?? EMPTY_DRAFT), ...patch },
    }));

  const [pending, setPending] = useState<GovernanceDecision | null>(null);
  const pendingRef = useRef(false);
  const [alert, setAlert] = useState<Alert | null>(null);
  const [undoable, setUndoable] = useState(false);
  const last = useRef<Last | null>(null);
  const focusTarget = useRef<{ to: FocusTarget; until: number } | null>(null);
  const wantFocus = (to: FocusTarget) => {
    focusTarget.current = { to, until: Date.now() + FOCUS_WINDOW_MS };
  };

  // GVR-11: one tenant per queue.
  const tenants = new Set(items.map((i) => i.tenant));
  useEffect(() => {
    if (tenants.size > 1) {
      warnOnce(
        "governance-review-tenants",
        "A governance queue holds one tenant only; items of several tenants were passed (GVR-11, G-50).",
      );
    }
  });

  // Moves focus after the render that made the target exist.
  useEffect(() => {
    const want = focusTarget.current;
    if (!want) return;
    if (Date.now() > want.until) {
      focusTarget.current = null;
      return;
    }
    let el: HTMLElement | null | undefined;
    if (want.to === "heading") el = headingRef.current;
    else if (want.to === "queue-heading") el = queueHeadingRef.current;
    else {
      const id = escape(want.to.row);
      el = rootRef.current?.querySelector<HTMLElement>(
        `[data-slot="list-item"][data-id="${id}"], [data-slot="table-row"][data-row-id="${id}"]`,
      );
    }
    if (el) {
      focusTarget.current = null;
      el.focus();
    }
  });

  const selectItem = (id: string) => setSelected(id);
  const openItem = (id: string) => {
    setSelected(id);
    setOpenRaw(true);
    onOpenItem?.(id);
  };
  const closeDetail = () => setOpenRaw(false);

  const move = (delta: 1 | -1) => {
    if (visible.length === 0) return;
    const at = visible.findIndex((i) => i.id === item?.id);
    const next = visible[Math.min(visible.length - 1, Math.max(0, at + delta))];
    if (!next) return;
    selectItem(next.id);
    wantFocus({ row: next.id });
  };

  const stage = (decision: GovernanceDecision) => {
    if (!item || unavailable || pendingRef.current) return;
    patchDraft(item.id, { staged: decision });
    reasonRef.current?.focus();
  };

  const undo = async () => {
    const at = last.current;
    if (!at) return;
    last.current = null;
    clearTimeout(at.timer);
    setUndoable(false);
    at.dismiss();
    try {
      await at.outcome.undo();
    } catch (e) {
      onError?.(e);
      return;
    }
    setDecided((prev) => {
      const next = new Set(prev);
      next.delete(at.item.id);
      return next;
    });
    setSelected(at.item.id);
    wantFocus(variant === "page" ? "heading" : { row: at.item.id });
    onUndone?.(at.item as TItem, at.decision);
    announce(m.undoneAnnouncement(at.item.name, at.item.version), {
      politeness: "polite",
      key: "governance-review:undone",
    });
  };

  const submit = async (decision: GovernanceDecision) => {
    if (!item || unavailable || pendingRef.current) return;
    const cur = item;
    const reason = draft.reason.trim();
    if (!isValidReason(reason)) {
      patchDraft(cur.id, { staged: decision, touched: true });
      reasonRef.current?.focus();
      return;
    }
    pendingRef.current = true;
    setPending(decision);
    setAlert(null);
    let outcome: GovernanceOutcome;
    try {
      outcome = await onDecide(cur as TItem, decision, reason);
    } catch (e) {
      onError?.(e);
      outcome = { ok: false, reason: "error", message: m.decideFailed };
    } finally {
      pendingRef.current = false;
      setPending(null);
    }
    if (!outcome.ok) {
      if (outcome.reason === "conflict") {
        setAlert({
          id: cur.id,
          kind: "conflict",
          decidedBy: outcome.decidedBy,
        });
        onConflict?.(cur as TItem, outcome.decidedBy);
      } else {
        setAlert({ id: cur.id, kind: "error", message: outcome.message });
      }
      return;
    }
    const at = visible.findIndex((i) => i.id === cur.id);
    const remaining = visible.filter((i) => i.id !== cur.id);
    const next = remaining[Math.min(at, remaining.length - 1)] ?? null;
    setDecided((prev) => new Set(prev).add(cur.id));
    setDrafts((prev) => {
      const { [cur.id]: _gone, ...rest } = prev;
      void _gone;
      return rest;
    });
    setSelected(next?.id ?? null);
    if (next) wantFocus("heading");
    else {
      setOpenRaw(false);
      wantFocus("queue-heading");
    }
    const text = (decision === "approve" ? m.approvedToast : m.blockedToast)(
      cur.name,
      cur.version,
      remaining.length,
    );
    if (last.current) {
      clearTimeout(last.current.timer);
    }
    const handle = toast({
      tone: "success",
      message: (
        <>
          {text} <Link href={outcome.activityHref}>{m.activityLink}</Link>
        </>
      ),
      action: { label: m.undoLabel, onSelect: () => undo() },
    });
    last.current = {
      item: cur,
      decision,
      outcome,
      dismiss: () => handle.dismiss(),
      timer: setTimeout(() => {
        last.current = null;
        setUndoable(false);
      }, UNDO_WINDOW_MS),
    };
    setUndoable(true);
  };

  const submitStaged = () => {
    if (draft.staged) void submit(draft.staged);
  };

  useShortcut(REGISTRY_ID.next, queueVisible ? () => move(1) : null);
  useShortcut(REGISTRY_ID.previous, queueVisible ? () => move(-1) : null);
  useShortcut(
    REGISTRY_ID.approve,
    detailVisible ? () => stage("approve") : null,
  );
  useShortcut(REGISTRY_ID.block, detailVisible ? () => stage("block") : null);
  useShortcut(REGISTRY_ID.submit, detailVisible ? submitStaged : null);
  useShortcut(REGISTRY_ID.undo, undoable ? () => void undo() : null);
  useShortcut(
    REGISTRY_ID.help,
    onShowShortcuts ? () => onShowShortcuts() : null,
  );

  // The clock is cleared with the component.
  useEffect(
    () => () => {
      if (last.current) clearTimeout(last.current.timer);
    },
    [],
  );

  const internal: Internal = {
    variant,
    messages: m,
    visible,
    item,
    staged: draft.staged,
    reason: draft.reason,
    showTooShort: draft.touched && !isValidReason(draft.reason),
    pending,
    alert,
    unavailable,
    statusProps:
      status === "error" && error
        ? { status: "error", error }
        : status === "loading"
          ? { status: "loading" }
          : { status: "ready" },
    queueFilter,
    lastReviewed,
    detailOpen,
    headingRef,
    queueHeadingRef,
    reasonRef,
    selectItem,
    openItem,
    closeDetail,
    setReason: (reason) => {
      if (item) patchDraft(item.id, { reason });
    },
    blurReason: () => {
      if (item && draft.reason.trim() !== "" && !isValidReason(draft.reason)) {
        patchDraft(item.id, { touched: true });
      }
    },
    stage,
    submit: (d) => void submit(d),
    submitStaged,
    renderEvidence: renderEvidence as Internal["renderEvidence"],
    renderDiff: renderDiff as Internal["renderDiff"],
    hasOnOpenItem: onOpenItem !== undefined,
  };
  void MIN_REASON_LENGTH;

  const ready = (status ?? "ready") === "ready";
  const showDetail = ready && visible.length > 0;

  let layout: ReactNode;
  if (variant === "split") {
    layout = (
      <div
        className={cn(
          "grid items-start gap-4",
          showDetail
            ? "grid-cols-[var(--master-w)_minmax(0,1fr)]"
            : "grid-cols-1",
        )}
      >
        <GovernanceQueue />
        {showDetail ? (
          <GovernanceDetail className="@min-[1600px]/x-governance-review:max-w-[1200px]" />
        ) : null}
      </div>
    );
  } else if (variant === "drawer") {
    layout = (
      <>
        <GovernanceQueue />
        <Drawer
          open={detailVisible && showDetail}
          onOpenChange={(open) => {
            if (!open) closeDetail();
          }}
        >
          <DrawerContent
            initialFocus={headingRef}
            onCloseAutoFocus={(event) => {
              event.preventDefault();
              if (item) {
                const id = escape(item.id);
                rootRef.current
                  ?.querySelector<HTMLElement>(
                    `[data-slot="table-row"][data-row-id="${id}"]`,
                  )
                  ?.focus();
              } else queueHeadingRef.current?.focus();
            }}
          >
            <GovernanceDetail />
          </DrawerContent>
        </Drawer>
      </>
    );
  } else {
    layout =
      detailVisible && showDetail ? <GovernanceDetail /> : <GovernanceQueue />;
  }

  return (
    <GovernanceContext value={internal}>
      <div
        data-slot="governance-review"
        data-variant={variant}
        {...rest}
        ref={mergedRef}
        className={cn(
          "@container/x-governance-review w-full min-w-0",
          className,
        )}
      >
        <div
          ref={widthRef}
          data-slot="governance-review-inner"
          className="min-w-0"
        >
          {layout}
        </div>
      </div>
    </GovernanceContext>
  );
}
