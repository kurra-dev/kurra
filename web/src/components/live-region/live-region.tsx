import {
  createContext,
  useContext,
  useEffect,
  useRef,
  useState,
  type ReactNode,
  type Ref,
} from "react";
import { Root as VisuallyHidden } from "@radix-ui/react-visually-hidden";

import { AnnounceContext } from "@/hooks";

import {
  createLiveRegionStore,
  type LogEntry,
  type LiveRegionStore,
} from "./live-region.store";

export type LiveRegionProviderProps = {
  children: ReactNode;
  /** Changes on navigation: flushes the pending polite queue (not on first mount). */
  routeKey?: string;
  /** Development only: a visible log of announcements and rejections. */
  devLog?: boolean;
  ref?: Ref<HTMLDivElement>;
};

const NestedContext = createContext(false);
let mounted = 0;

function DevLog({ store }: { store: LiveRegionStore }) {
  const [entries, setEntries] = useState<readonly LogEntry[]>([]);
  useEffect(() => store.subscribe(setEntries), [store]);
  return (
    <ol
      data-slot="live-region-log"
      aria-hidden="true"
      className="fixed right-4 bottom-4 m-0 grid max-h-[300px] w-[360px] max-w-full list-none gap-1 overflow-y-auto rounded-control bg-bg-inset p-2 text-mono-small text-fg-default"
    >
      {entries.map((e) => (
        <li key={e.id} className="flex gap-2">
          <span className="text-fg-muted">{e.region}</span>
          <span className="min-w-0 [overflow-wrap:anywhere]">{e.text}</span>
          <span className="text-fg-muted">{e.reason}</span>
        </li>
      ))}
    </ol>
  );
}

/** Renders the app tree, then the one polite and one assertive region (CC-41, LVR-01). */
export function LiveRegionProvider({
  children,
  routeKey,
  devLog = false,
  ref,
}: LiveRegionProviderProps) {
  const nested = useContext(NestedContext);
  if (nested && import.meta.env.DEV) {
    throw new Error(
      "LiveRegionProvider is already mounted; use one per app (LVR-01).",
    );
  }
  const [store] = useState(createLiveRegionStore);
  const previousRoute = useRef(routeKey);

  useEffect(() => {
    if (mounted > 0 && import.meta.env.DEV) {
      throw new Error(
        "LiveRegionProvider is already mounted; use one per app (LVR-01).",
      );
    }
    mounted++;
    store.start();
    return () => {
      mounted--;
      store.stop();
    };
  }, [store]);

  useEffect(() => {
    if (previousRoute.current === routeKey) return;
    previousRoute.current = routeKey;
    store.flushPolite();
  }, [routeKey, store]);

  return (
    <NestedContext.Provider value={true}>
      <AnnounceContext.Provider value={store.announce}>
        {children}
      </AnnounceContext.Provider>
      <div data-slot="live-region" ref={ref}>
        <VisuallyHidden asChild>
          <div
            data-slot="live-region-polite"
            role="status"
            aria-live="polite"
            aria-atomic="true"
            ref={(el) => store.setElement("polite", el)}
          />
        </VisuallyHidden>
        <VisuallyHidden asChild>
          <div
            data-slot="live-region-assertive"
            role="alert"
            aria-live="assertive"
            aria-atomic="true"
            ref={(el) => store.setElement("assertive", el)}
          />
        </VisuallyHidden>
        {import.meta.env.DEV && devLog ? <DevLog store={store} /> : null}
      </div>
    </NestedContext.Provider>
  );
}
