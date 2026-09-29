export type LiveRegionPoliteness = "polite" | "assertive";

export type AnnounceOptions = {
  /** Default `"polite"` (LVR-07). */
  readonly politeness?: LiveRegionPoliteness;
  /** Same key in the same region replaces the queued message (LVR-05). */
  readonly key?: string;
};

/** Never pass a secret, token, digest of a secret, URL with a token or copied value (LVR-08). */
export type Announce = (message: string, options?: AnnounceOptions) => void;

export const LIVE_REGION_TIMING = {
  settleMs: 100,
  gapMs: 500,
  assertiveGapMs: 1000,
  dedupeMs: 1000,
  clearMs: 5000,
  politeDepth: 5,
  assertiveDepth: 3,
  maxLength: 120,
} as const;

export type LogStatus =
  "queued" | "spoken" | "dropped" | "rejected" | "cleared";

export type LogEntry = {
  id: number;
  at: number;
  region: LiveRegionPoliteness;
  text: string;
  status: LogStatus;
  reason: string;
};

type Entry = { text: string; key?: string; logId: number };

type Region = {
  el: HTMLElement | null;
  pending: Entry[];
  busy: boolean;
  inflight: Entry | null;
  inflightAt: number;
  lastWriteAt: number;
  lastByText: Map<string, number>;
  emptyTimer: ReturnType<typeof setTimeout> | null;
  writeTimer: ReturnType<typeof setTimeout> | null;
  clearTimer: ReturnType<typeof setTimeout> | null;
  pumpTimer: ReturnType<typeof setTimeout> | null;
};

const MARKUP = /<[A-Za-z/!]/;

function makeRegion(): Region {
  return {
    el: null,
    pending: [],
    busy: false,
    inflight: null,
    inflightAt: 0,
    lastWriteAt: -Infinity,
    lastByText: new Map(),
    emptyTimer: null,
    writeTimer: null,
    clearTimer: null,
    pumpTimer: null,
  };
}

export type LiveRegionStore = {
  announce: Announce;
  setElement: (region: LiveRegionPoliteness, el: HTMLElement | null) => void;
  start: () => void;
  stop: () => void;
  flushPolite: () => void;
  subscribe: (fn: (entries: readonly LogEntry[]) => void) => () => void;
};

/** Framework-free queue; timers use setTimeout and Date.now() so fake timers drive it. */
export function createLiveRegionStore(): LiveRegionStore {
  const regions: Record<LiveRegionPoliteness, Region> = {
    polite: makeRegion(),
    assertive: makeRegion(),
  };
  let ready = false;
  // Announcements made by a child's mount effect run before the provider's own effect starts the store.
  let early: Array<Parameters<Announce>> = [];
  let nextId = 1;
  let log: LogEntry[] = [];
  const listeners = new Set<(entries: readonly LogEntry[]) => void>();

  const emit = () => {
    for (const fn of listeners) fn(log);
  };
  const record = (
    region: LiveRegionPoliteness,
    text: string,
    status: LogStatus,
    reason: string,
  ): number => {
    const id = nextId++;
    if (import.meta.env.DEV) {
      log = [
        ...log,
        { id, at: Date.now(), region, text, status, reason },
      ].slice(-50);
      emit();
    }
    return id;
  };
  const update = (id: number, status: LogStatus, reason: string) => {
    if (!import.meta.env.DEV) return;
    log = log.map((e) => (e.id === id ? { ...e, status, reason } : e));
    emit();
  };
  const reject = (
    region: LiveRegionPoliteness,
    text: string,
    reason: string,
  ) => {
    if (!import.meta.env.DEV) return;
    console.warn(`LiveRegion: announcement ${reason}.`);
    record(region, text, "rejected", reason);
  };

  const setText = (r: Region, text: string) => {
    if (r.el) r.el.textContent = text;
  };

  const pump = (name: LiveRegionPoliteness) => {
    const r = regions[name];
    if (r.busy || !ready) return;
    if (r.pending.length === 0) return;
    const { settleMs, gapMs, assertiveGapMs, clearMs } = LIVE_REGION_TIMING;
    const gap = name === "assertive" ? assertiveGapMs : gapMs;
    const now = Date.now();
    // Stay pending (replaceable, flushable) until the region would be emptied for the next write.
    const dueAt = r.lastWriteAt + gap - settleMs;
    if (now < dueAt) {
      r.pumpTimer ??= setTimeout(() => {
        r.pumpTimer = null;
        pump(name);
      }, dueAt - now);
      return;
    }
    const entry = r.pending.shift()!;
    const writeAt = Math.max(now + settleMs, r.lastWriteAt + gap);
    r.busy = true;
    r.inflight = entry;
    r.inflightAt = writeAt;
    r.lastWriteAt = writeAt;
    r.lastByText.set(entry.text, writeAt);
    r.emptyTimer = setTimeout(
      () => {
        r.emptyTimer = null;
        if (r.clearTimer) clearTimeout(r.clearTimer);
        r.clearTimer = null;
        setText(r, "");
      },
      Math.max(0, writeAt - settleMs - now),
    );
    r.writeTimer = setTimeout(() => {
      r.writeTimer = null;
      r.busy = false;
      r.inflight = null;
      setText(r, entry.text);
      update(entry.logId, "spoken", "spoken");
      r.clearTimer = setTimeout(() => {
        r.clearTimer = null;
        setText(r, "");
        record(name, "", "cleared", "region cleared");
      }, clearMs);
      pump(name);
    }, writeAt - now);
  };

  const announce: Announce = (message, options) => {
    const name = options?.politeness ?? "polite";
    const text = typeof message === "string" ? message.trim() : "";
    if (
      text.length === 0 ||
      text.length > LIVE_REGION_TIMING.maxLength ||
      MARKUP.test(text)
    ) {
      reject(
        name,
        String(message),
        "rejected: empty, over 120 characters or markup",
      );
      return;
    }
    if (!ready) {
      early.push([message, options]);
      return;
    }
    const r = regions[name];
    const seen = r.lastByText.get(text);
    if (
      (seen !== undefined && Date.now() - seen < LIVE_REGION_TIMING.dedupeMs) ||
      r.pending.some((e) => e.text === text)
    ) {
      record(name, text, "dropped", "dropped: duplicate within 1 s");
      return;
    }
    const key = options?.key;
    // Still settling (not yet written): a same-key message replaces it in place.
    if (key !== undefined && r.inflight?.key === key) {
      r.lastByText.delete(r.inflight.text);
      r.inflight.text = text;
      r.lastByText.set(text, r.inflightAt);
      update(r.inflight.logId, "queued", "queued");
      return;
    }
    const same =
      key === undefined ? -1 : r.pending.findIndex((e) => e.key === key);
    if (same >= 0) {
      const old = r.pending[same]!;
      update(old.logId, "dropped", "replaced by a newer message");
      r.pending[same] = {
        text,
        key,
        logId: record(name, text, "queued", "queued"),
      };
    } else {
      const depth =
        name === "assertive"
          ? LIVE_REGION_TIMING.assertiveDepth
          : LIVE_REGION_TIMING.politeDepth;
      if (r.pending.length >= depth) {
        const old = r.pending.shift()!;
        update(old.logId, "dropped", "dropped: queue full");
      }
      r.pending.push({
        text,
        key,
        logId: record(name, text, "queued", "queued"),
      });
    }
    pump(name);
  };

  const stop = () => {
    ready = false;
    early = [];
    for (const r of Object.values(regions)) {
      for (const t of [r.emptyTimer, r.writeTimer, r.clearTimer, r.pumpTimer])
        if (t) clearTimeout(t);
      r.emptyTimer = r.writeTimer = r.clearTimer = r.pumpTimer = null;
      r.pending = [];
      r.busy = false;
      r.inflight = null;
      r.lastWriteAt = -Infinity;
      r.lastByText.clear();
      setText(r, "");
    }
  };

  return {
    announce,
    setElement: (name, el) => {
      regions[name].el = el;
    },
    start: () => {
      ready = true;
      const queued = early;
      early = [];
      for (const [message, options] of queued) announce(message, options);
    },
    stop,
    flushPolite: () => {
      for (const e of regions.polite.pending)
        update(e.logId, "dropped", "dropped: route change");
      regions.polite.pending = [];
    },
    subscribe: (fn) => {
      listeners.add(fn);
      fn(log);
      return () => {
        listeners.delete(fn);
      };
    },
  };
}
