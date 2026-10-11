import { useEffect, useRef } from "react";

import { useAnnounce } from "@/hooks";

import type { ProgressMessages } from "./progress-meter.messages";
import { type QuotaState } from "./progress-meter.math";

const MIN_GAP_MS = 10_000;
const LEVEL: Record<QuotaState, number> = { ok: 0, warn: 1, over: 2 };

/**
 * Upward threshold crossings only, once each (PRG-06). A crossing re-arms when usage drops back
 * below it. At most one message per 10s: a second one waits, and a newer one replaces it.
 */
export function useQuotaAnnouncements(
  label: string,
  state: QuotaState,
  percent: number,
  messages: ProgressMessages,
) {
  const announce = useAnnounce();
  const level = useRef(LEVEL[state]);
  const last = useRef(Number.NEGATIVE_INFINITY);
  const pending = useRef<string | null>(null);
  const timer = useRef<ReturnType<typeof setTimeout> | null>(null);
  const latest = useRef({ label, percent, messages, announce });
  latest.current = { label, percent, messages, announce };

  useEffect(() => {
    const next = LEVEL[state];
    const prev = level.current;
    level.current = next;
    if (next < prev) {
      pending.current = null;
      if (timer.current) clearTimeout(timer.current);
      timer.current = null;
      return;
    }
    if (next === prev) return;
    const { label: l, percent: p, messages: m, announce: say } = latest.current;
    const text =
      state === "over"
        ? m.quotaReachedAnnouncement(l)
        : m.quotaAnnouncement(l, p);
    const wait = last.current + MIN_GAP_MS - Date.now();
    if (wait <= 0) {
      last.current = Date.now();
      say(text, { politeness: "polite" });
      return;
    }
    pending.current = text;
    if (!timer.current) {
      timer.current = setTimeout(() => {
        timer.current = null;
        const t = pending.current;
        pending.current = null;
        if (t === null) return;
        last.current = Date.now();
        latest.current.announce(t, { politeness: "polite" });
      }, wait);
    }
  }, [state]);

  useEffect(
    () => () => {
      if (timer.current) clearTimeout(timer.current);
    },
    [],
  );
}

/** Job announcements: start, done and failed only (PRG-06). */
export function useJobAnnouncements(
  label: string,
  state: "running" | "done" | "failed",
  messages: ProgressMessages,
) {
  const announce = useAnnounce();
  const prev = useRef<string | null>(null);
  useEffect(() => {
    if (prev.current === state) return;
    const first = prev.current === null;
    prev.current = state;
    if (state === "running") {
      announce(messages.jobStarted(label), { politeness: "polite" });
    } else if (!first) {
      announce(
        state === "done" ? messages.jobDone(label) : messages.jobFailed(label),
        { politeness: "polite" },
      );
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps -- announce on a state change only
  }, [state]);
}

/** Fires when the threshold state changes after mount, never on mount (PRG-09). */
export function useThresholdChange(
  state: QuotaState,
  onChange: ((s: QuotaState) => void) | undefined,
) {
  const prev = useRef(state);
  const cb = useRef(onChange);
  cb.current = onChange;
  useEffect(() => {
    if (prev.current === state) return;
    prev.current = state;
    cb.current?.(state);
  }, [state]);
}
