// The shared layer-0 `hooks` module (R-27, D-41). Explicit exports only (CC-04).
export { warnOnce } from "./dev";
export {
  useMediaQuery,
  useCoarsePointer,
  useFinePointer,
  useReducedMotion,
} from "./media";
export {
  useDelayedFlag,
  LOADING_DELAY_MS,
  LOADING_MIN_MS,
} from "./use-delayed-flag";
export type { DelayedFlagOptions } from "./use-delayed-flag";
export { useIsTruncated } from "./use-is-truncated";
export {
  useContainerWidth,
  useElementContainerWidth,
  findNamedContainer,
} from "./use-container-width";
export { usePresentation, SHEET_UNDER_PX } from "./use-presentation";
export type { Presentation } from "./use-presentation";
export { useControllableState } from "./use-controllable-state";
export type { ControllableStateOptions } from "./use-controllable-state";
export { useMergedRef, mergeRefs } from "./use-merged-ref";
export { useAnnounce, AnnounceContext } from "./use-announce";
export type { Announce, AnnounceOptions, Politeness } from "./use-announce";
export { truncateMiddle, truncateDigest, ELLIPSIS } from "./truncate";
export type { TruncateMiddleOptions, TruncateDigestOptions } from "./truncate";
export { formatUtcTimestamp, EMPTY_VALUE } from "./format";
export { useUnavailable } from "./use-unavailable";
export type { UnavailableState } from "./use-unavailable";
