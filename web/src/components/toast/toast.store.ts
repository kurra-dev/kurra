import { isValidElement, type ReactNode } from "react";

import { warnOnce } from "@/hooks";

export type ToastTone = "info" | "success" | "error";
export type ToastRole = "status" | "alert";
export type ToastPauseReason = "pointer" | "focus" | "window" | "modal";

export const TOAST_MAX_VISIBLE = 3 as const;
export const TOAST_DURATION_MS = { plain: 5000, withAction: 10000 } as const;
export const TOAST_COALESCE_WINDOW_MS = 2000 as const;
export const TOAST_EXIT_MS = 100;
const MAX_LENGTH = 80;

export type ToastAction = {
  /** Verb, for example "Undo" or "View". Also the Radix alternative text. */
  readonly label: string;
  /** For Undo this MUST perform the exact inverse within the window (TST-07). */
  readonly onSelect: () => void | Promise<void>;
};
export type ToastCoalesce = {
  readonly key: string;
  readonly message: (count: number) => ReactNode;
};

type ToastBase = {
  readonly message: ReactNode;
  readonly id?: string;
  readonly coalesce?: ToastCoalesce;
};
export type ToastInput = ToastBase &
  (
    | { readonly tone?: "success" | "info"; readonly action?: ToastAction }
    | { readonly tone: "error"; readonly action?: never }
  );
export type ToastOptions = {
  readonly id?: string;
  readonly action?: ToastAction;
  readonly coalesce?: ToastCoalesce;
};
export type ToastErrorOptions = {
  readonly id?: string;
  readonly coalesce?: ToastCoalesce;
};

export type ToastRecord = {
  readonly id: string;
  readonly tone: ToastTone;
  readonly role: ToastRole;
  readonly message: ReactNode;
  readonly action: ToastAction | null;
  readonly durationMs: number | null;
  readonly phase: "visible" | "closing";
  readonly count: number;
};
export type ToastSnapshot = {
  readonly visible: readonly ToastRecord[];
  readonly queuedCount: number;
};

export type ToastHandle = {
  readonly id: string;
  dismiss(): void;
  update(message: ReactNode): void;
};

export type ToastStore = {
  add(input: ToastInput): ToastHandle;
  dismiss(id: string): void;
  clear(): void;
  setMaxVisible(count: number): void;
  setExitMs(ms: number): void;
  pause(reason: ToastPauseReason): void;
  resume(reason: ToastPauseReason): void;
  subscribe(listener: () => void): () => void;
  getSnapshot(): ToastSnapshot;
};

export type ToastApi = {
  (input: ToastInput): ToastHandle;
  success(message: ReactNode, options?: ToastOptions): ToastHandle;
  info(message: ReactNode, options?: ToastOptions): ToastHandle;
  error(message: ReactNode, options?: ToastErrorOptions): ToastHandle;
  dismiss(id: string): void;
  clear(): void;
};

type Entry = {
  rec: ToastRecord;
  coalesce: ToastCoalesce | null;
  lastUpdate: number;
  remaining: number;
  startedAt: number | null;
  timer: ReturnType<typeof setTimeout> | null;
  exitTimer: ReturnType<typeof setTimeout> | null;
};

type Queued = {
  id: string;
  tone: ToastTone;
  message: ReactNode;
  action: ToastAction | null;
  coalesce: ToastCoalesce | null;
  count: number;
  lastUpdate: number;
};

function textOf(node: ReactNode): string {
  if (typeof node === "string" || typeof node === "number") return String(node);
  if (Array.isArray(node)) return node.map(textOf).join("");
  if (isValidElement<{ children?: ReactNode }>(node)) {
    return textOf(node.props.children);
  }
  return "";
}

function checkCopy(message: ReactNode): void {
  const text = textOf(message).trim();
  if (text === "") return;
  if (text.length > MAX_LENGTH) {
    warnOnce(
      `toast-length:${text}`,
      `A toast message is one sentence of at most ${MAX_LENGTH} characters (TST-09).`,
    );
  }
  if (text.includes("!")) {
    warnOnce(
      `toast-bang:${text}`,
      "A toast message has no exclamation mark (TST-09, G-46).",
    );
  }
  if (/\bkt_[A-Za-z0-9]{16,}|\bBearer\s+\S{12,}|\beyJ[\w-]{10,}\./.test(text)) {
    warnOnce(
      `toast-secret:${text.slice(0, 12)}`,
      "A toast never shows a token value or credential (TST-04, G-54).",
    );
  }
}

const durationOf = (tone: ToastTone, action: ToastAction | null) =>
  tone === "error"
    ? null
    : action
      ? TOAST_DURATION_MS.withAction
      : TOAST_DURATION_MS.plain;

export type CreateToastStoreOptions = {
  /** Timers stay stopped while nothing subscribes, so a call made before mount is not spent unseen. */
  holdUntilSubscribed?: boolean;
};

export function createToastStore(
  options: CreateToastStoreOptions = {},
): ToastStore {
  const hold = options.holdUntilSubscribed === true;
  const listeners = new Set<() => void>();
  const reasons = new Set<ToastPauseReason>();
  let entries: Entry[] = [];
  let queue: Queued[] = [];
  let maxVisible: number = TOAST_MAX_VISIBLE;
  let exitMs = TOAST_EXIT_MS;
  let seq = 0;
  let snapshot: ToastSnapshot = { visible: [], queuedCount: 0 };

  const emit = () => {
    snapshot = {
      visible: entries.map((e) => e.rec),
      queuedCount: queue.length,
    };
    for (const l of [...listeners]) l();
  };

  const isPaused = (e: Entry) =>
    (hold && listeners.size === 0) ||
    reasons.has("pointer") ||
    reasons.has("focus") ||
    reasons.has("window") ||
    (reasons.has("modal") && e.rec.action !== null);

  const sync = (e: Entry) => {
    const run =
      e.rec.phase === "visible" && e.rec.durationMs !== null && !isPaused(e);
    if (run && e.timer === null) {
      e.startedAt = Date.now();
      e.timer = setTimeout(() => {
        e.timer = null;
        dismiss(e.rec.id);
      }, e.remaining);
    } else if (!run && e.timer !== null) {
      clearTimeout(e.timer);
      e.timer = null;
      if (e.startedAt !== null) {
        e.remaining = Math.max(0, e.remaining - (Date.now() - e.startedAt));
      }
    }
  };
  const syncAll = () => entries.forEach(sync);

  const restart = (e: Entry) => {
    if (e.timer !== null) clearTimeout(e.timer);
    e.timer = null;
    e.startedAt = null;
    e.remaining = e.rec.durationMs ?? 0;
    sync(e);
  };

  const create = (q: Queued): Entry => {
    const durationMs = durationOf(q.tone, q.action);
    return {
      rec: {
        id: q.id,
        tone: q.tone,
        role: q.tone === "error" ? "alert" : "status",
        message: q.message,
        action: q.action,
        durationMs,
        phase: "visible",
        count: q.count,
      },
      coalesce: q.coalesce,
      lastUpdate: q.lastUpdate,
      remaining: durationMs ?? 0,
      startedAt: null,
      timer: null,
      exitTimer: null,
    };
  };

  const promote = () => {
    while (entries.length < maxVisible && queue.length > 0) {
      const q = queue.shift();
      if (!q) break;
      const e = create(q);
      entries.push(e);
      sync(e);
    }
  };

  const remove = (id: string) => {
    const e = entries.find((x) => x.rec.id === id);
    if (!e) return;
    if (e.timer !== null) clearTimeout(e.timer);
    if (e.exitTimer !== null) clearTimeout(e.exitTimer);
    entries = entries.filter((x) => x !== e);
    promote();
    emit();
  };

  const close = (e: Entry) => {
    if (e.rec.phase === "closing") return;
    if (e.timer !== null) clearTimeout(e.timer);
    e.timer = null;
    e.rec = { ...e.rec, phase: "closing" };
    if (exitMs <= 0) {
      entries = entries.filter((x) => x !== e);
      promote();
    } else {
      e.exitTimer = setTimeout(() => remove(e.rec.id), exitMs);
    }
  };

  function dismiss(id: string) {
    const e = entries.find((x) => x.rec.id === id);
    if (e) {
      close(e);
      emit();
      return;
    }
    const before = queue.length;
    queue = queue.filter((q) => q.id !== id);
    if (queue.length !== before) emit();
  }

  const update = (id: string, message: ReactNode) => {
    checkCopy(message);
    const e = entries.find((x) => x.rec.id === id);
    if (e) {
      if (e.rec.phase === "closing") return;
      e.rec = { ...e.rec, message };
      e.lastUpdate = Date.now();
      restart(e);
      emit();
      return;
    }
    const q = queue.find((x) => x.id === id);
    if (q) {
      q.message = message;
      q.lastUpdate = Date.now();
      emit();
    }
  };

  const handleFor = (id: string): ToastHandle => ({
    id,
    dismiss: () => dismiss(id),
    update: (message) => update(id, message),
  });

  const add = (input: ToastInput): ToastHandle => {
    checkCopy(input.message);
    const now = Date.now();
    const tone: ToastTone = input.tone ?? "success";
    const action = tone === "error" ? null : (input.action ?? null);
    const coalesce = input.coalesce ?? null;

    if (input.id !== undefined) {
      const live = entries.find((x) => x.rec.id === input.id);
      if (live && live.rec.phase === "closing") remove(live.rec.id);
      const open = entries.find((x) => x.rec.id === input.id);
      if (open) {
        open.rec = {
          ...open.rec,
          tone,
          role: tone === "error" ? "alert" : "status",
          message: input.message,
          action,
          durationMs: durationOf(tone, action),
          count: 1,
        };
        open.coalesce = coalesce;
        open.lastUpdate = now;
        restart(open);
        emit();
        return handleFor(open.rec.id);
      }
      const queued = queue.find((x) => x.id === input.id);
      if (queued) {
        Object.assign(queued, {
          tone,
          message: input.message,
          action,
          coalesce,
          count: 1,
          lastUpdate: now,
        });
        emit();
        return handleFor(queued.id);
      }
    }

    if (coalesce) {
      const merged = entries.find(
        (x) =>
          x.rec.phase === "visible" &&
          x.coalesce?.key === coalesce.key &&
          now - x.lastUpdate <= TOAST_COALESCE_WINDOW_MS,
      );
      if (merged) {
        const count = merged.rec.count + 1;
        merged.rec = { ...merged.rec, count, message: coalesce.message(count) };
        merged.coalesce = coalesce;
        merged.lastUpdate = now;
        restart(merged);
        emit();
        return handleFor(merged.rec.id);
      }
      const waiting = queue.find(
        (x) =>
          x.coalesce?.key === coalesce.key &&
          now - x.lastUpdate <= TOAST_COALESCE_WINDOW_MS,
      );
      if (waiting) {
        waiting.count += 1;
        waiting.message = coalesce.message(waiting.count);
        waiting.coalesce = coalesce;
        waiting.lastUpdate = now;
        emit();
        return handleFor(waiting.id);
      }
    }

    const id = input.id ?? `toast-${++seq}`;
    const q: Queued = {
      id,
      tone,
      message: input.message,
      action,
      coalesce,
      count: 1,
      lastUpdate: now,
    };
    queue.push(q);
    promote();
    emit();
    return handleFor(id);
  };

  return {
    add,
    dismiss,
    clear() {
      queue = [];
      for (const e of [...entries]) close(e);
      emit();
    },
    setMaxVisible(count) {
      maxVisible = Math.max(1, Math.floor(count));
      const before = entries.length;
      promote();
      if (entries.length !== before) emit();
    },
    setExitMs(ms) {
      exitMs = Math.max(0, ms);
    },
    pause(reason) {
      if (reasons.has(reason)) return;
      reasons.add(reason);
      syncAll();
    },
    resume(reason) {
      if (!reasons.delete(reason)) return;
      syncAll();
    },
    subscribe(listener) {
      listeners.add(listener);
      if (hold && listeners.size === 1) syncAll();
      return () => {
        listeners.delete(listener);
        if (hold && listeners.size === 0) syncAll();
      };
    },
    getSnapshot: () => snapshot,
  };
}

const apis = new WeakMap<ToastStore, ToastApi>();

/** The imperative API bound to one store; the same object every time for the same store. */
export function toastApiFor(store: ToastStore): ToastApi {
  const cached = apis.get(store);
  if (cached) return cached;
  const api = Object.assign((input: ToastInput) => store.add(input), {
    success: (message: ReactNode, options?: ToastOptions) =>
      store.add({ ...options, message, tone: "success" }),
    info: (message: ReactNode, options?: ToastOptions) =>
      store.add({ ...options, message, tone: "info" }),
    error: (message: ReactNode, options?: ToastErrorOptions) =>
      store.add({ ...options, message, tone: "error" }),
    dismiss: (id: string) => store.dismiss(id),
    clear: () => store.clear(),
  }) satisfies ToastApi;
  apis.set(store, api);
  return api;
}

export const defaultToastStore: ToastStore = createToastStore({
  holdUntilSubscribed: true,
});

export const toast: ToastApi = toastApiFor(defaultToastStore);
