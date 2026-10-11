import { useCallback, type Ref, type RefCallback } from "react";

type AnyRef<T> = Ref<T> | undefined;

/** Merge refs into one stable callback ref (CC-12). Cleanup-returning callback refs are supported (React 19). */
export function mergeRefs<T>(...refs: AnyRef<T>[]): RefCallback<T> {
  return (node) => {
    const cleanups: (() => void)[] = [];
    for (const ref of refs) {
      if (typeof ref === "function") {
        const cleanup = ref(node);
        cleanups.push(
          typeof cleanup === "function" ? cleanup : () => ref(null),
        );
      } else if (ref) {
        ref.current = node;
        cleanups.push(() => {
          ref.current = null;
        });
      }
    }
    return () => cleanups.forEach((fn) => fn());
  };
}

export function useMergedRef<T>(...refs: AnyRef<T>[]): RefCallback<T> {
  // eslint-disable-next-line react-hooks/exhaustive-deps -- refs are the dependency list by design
  return useCallback(mergeRefs(...refs), refs);
}
