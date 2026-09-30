export { OverlayStack } from "./overlay-stack";
export type { OverlayStackProps } from "./overlay-stack";
export {
  useOverlayStack,
  useIsModalOpen,
  useOpenModalCount,
  useOverlayContainer,
  useOverlayEscapeClaim,
  useOverlayBottomInset,
  useShortcutGate,
} from "./overlay-hooks";
export type {
  OverlayStackContext,
  ShortcutIntent,
  ShortcutGateResult,
} from "./overlay-hooks";
export { useOverlayLayer } from "./use-overlay-layer";
export type {
  UseOverlayLayerOptions,
  OverlayLayerState,
} from "./use-overlay-layer";
export { OverlayEntryScope } from "./overlay-entry-scope";
export { resolveScopeAttributes, useScopeAttributes } from "./overlay-scope";
export {
  overlayOpenMatrix,
  overlayLayerClassName,
} from "./overlay-stack.matrix";
export { OverlayRefusalError } from "./overlay-stack.types";
export type {
  OverlayKind,
  OverlayLayer,
  OverlayPresentation,
  OverlayOpener,
  OverlayRuleId,
  OverlayRefusal,
  OverlayOpenDecision,
  OverlayOpenerRow,
  OverlayTargetColumn,
  ScopeAttributes,
} from "./overlay-stack.types";
export {
  ModalLayer,
  ModalLayerTrigger,
  ModalLayerContent,
  ModalLayerTitle,
  ModalLayerDescription,
  ModalLayerClose,
} from "./modal-layer";
export type {
  ModalLayerProps,
  ModalLayerTriggerProps,
  ModalLayerContentProps,
  ModalLayerTitleProps,
  ModalLayerDescriptionProps,
  ModalLayerCloseProps,
} from "./modal-layer";
