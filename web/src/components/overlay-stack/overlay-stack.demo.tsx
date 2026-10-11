/* eslint-disable lingui/no-unlocalized-strings -- gallery scene with fixture text, not product copy */
import { createPortal } from "react-dom";
import { useRef, useState } from "react";
import { createRoot, type Root } from "react-dom/client";

import {
  ModalLayer,
  ModalLayerClose,
  ModalLayerContent,
  ModalLayerTitle,
  OverlayEntryScope,
  OverlayStack,
  useOverlayBottomInset,
  useOverlayLayer,
} from "./index";

// Browser-only harness for the Playwright cases (P1 to P10). Not part of the public API.
const copy = {
  registry: "Registry",
  addUpstream: "Add upstream",
  openDrawer: "Open drawer",
  toast: "Show toast",
  route: "Route change",
  usePreset: "Use preset",
  presets: "Presets",
  npmjs: "npmjs",
  hint: "Credentials are added on the Credentials tab",
  saved: "Saved",
  cancel: "Cancel",
  close: "Close",
  drawerTitle: "lodash-es 4.17.22",
  topbar: "Top bar",
  sidebar: "Sidebar",
  sticky: "Sticky header",
  row: "Row",
  sheetTitle: "Actions",
  sheetFooter: "Sheet footer",
  openSheet: "Open sheet",
  deleteVersion: "Delete version",
  confirmTitle: "Delete lodash-es 4.17.22?",
};

function Surface({
  kind,
  open,
  onOpenChange,
  label,
  style,
  className,
  children,
}: {
  kind: "menu" | "tooltip" | "toast";
  open: boolean;
  onOpenChange: (open: boolean) => void;
  label: string;
  className?: string;
  style?: React.CSSProperties;
  children?: React.ReactNode;
}) {
  const o = useOverlayLayer({ kind, open, onOpenChange });
  if (!o.open || !o.container) return null;
  return createPortal(
    <div
      role={kind === "menu" ? "menu" : "status"}
      aria-label={label}
      style={style}
      {...o.surfaceProps}
      className={`${o.layerClassName} pointer-events-auto fixed rounded-panel border border-border-default bg-bg-raised p-3 text-small text-fg-default ${className ?? ""}`}
    >
      <OverlayEntryScope id={o.id}>{children}</OverlayEntryScope>
    </div>,
    o.container,
  );
}

function SheetFooter() {
  const ref = useRef<HTMLDivElement>(null);
  useOverlayBottomInset(ref);
  return (
    <div
      ref={ref}
      className="sticky bottom-0 bg-bg-raised p-4 text-small text-fg-default"
    >
      {copy.sheetFooter}
    </div>
  );
}

function Demo() {
  const [path, setPath] = useState("/registry");
  const [dialog, setDialog] = useState(false);
  const [drawer, setDrawer] = useState(false);
  const [sheet, setSheet] = useState(false);
  const [confirm, setConfirm] = useState(false);
  const [menu, setMenu] = useState(false);
  const [tip, setTip] = useState(false);
  const [toast, setToast] = useState(false);
  return (
    <OverlayStack pathname={path}>
      <div className="min-h-[3000px] overflow-x-clip">
        <header className="fixed inset-x-0 top-0 z-topbar h-10 bg-bg-surface px-4 py-2">
          {copy.topbar}
        </header>
        <nav
          aria-label={copy.sidebar}
          className="fixed bottom-0 left-0 top-10 z-sidebar w-40 bg-bg-subtle p-2"
        >
          {copy.sidebar}
        </nav>
        <div
          className="sticky top-10 z-sticky bg-bg-canvas p-2"
          style={{ marginInlineStart: 160 }}
        >
          {copy.sticky}
        </div>
        <main className="p-4" style={{ marginInlineStart: 160 }}>
          <h1 className="text-page">{path}</h1>
          <p data-first-content className="text-body">
            {copy.registry}
          </p>
          <div className="flex flex-wrap gap-2">
            <button onClick={() => setDialog(true)}>{copy.addUpstream}</button>
            <button onClick={() => setDrawer(true)}>{copy.openDrawer}</button>
            <button onClick={() => setSheet(true)}>{copy.openSheet}</button>
            <button onClick={() => setToast(true)}>{copy.toast}</button>
            <button onClick={() => setPath((p) => `${p}x`)}>
              {copy.route}
            </button>
          </div>
        </main>
        <ModalLayer kind="dialog" open={dialog} onOpenChange={setDialog}>
          <ModalLayerContent
            aria-describedby={undefined}
            className="fixed w-dialog-sm rounded-panel bg-bg-raised p-4"
            style={{ left: 200, top: 160 }}
          >
            <ModalLayerTitle>{copy.addUpstream}</ModalLayerTitle>
            <div className="flex gap-2">
              <button onClick={() => setMenu(true)}>{copy.usePreset}</button>
              <button
                onMouseEnter={() => setTip(true)}
                onMouseLeave={() => setTip(false)}
                onFocus={() => setTip(true)}
                onBlur={() => setTip(false)}
              >
                ?
              </button>
            </div>
            <ModalLayerClose>{copy.cancel}</ModalLayerClose>
            <Surface
              kind="menu"
              open={menu}
              onOpenChange={setMenu}
              label={copy.presets}
              style={{ left: 200, top: 260 }}
            >
              <div role="menuitem">{copy.npmjs}</div>
            </Surface>
            <Surface
              kind="tooltip"
              open={tip}
              onOpenChange={setTip}
              label={copy.hint}
              style={{ left: 200, top: 210 }}
            >
              {copy.hint}
            </Surface>
          </ModalLayerContent>
        </ModalLayer>
        <ModalLayer kind="drawer" open={drawer} onOpenChange={setDrawer}>
          <ModalLayerContent
            aria-describedby={undefined}
            className="fixed inset-y-0 right-0 w-drawer bg-bg-raised p-4"
          >
            <ModalLayerTitle>{copy.drawerTitle}</ModalLayerTitle>
            <button onClick={() => setConfirm(true)}>
              {copy.deleteVersion}
            </button>
            <ModalLayerClose>{copy.close}</ModalLayerClose>
          </ModalLayerContent>
        </ModalLayer>
        <ModalLayer kind="confirm" open={confirm} onOpenChange={setConfirm}>
          <ModalLayerContent
            aria-describedby={undefined}
            className="fixed rounded-panel bg-bg-raised p-4"
            style={{ left: 200, top: 200 }}
          >
            <ModalLayerTitle>{copy.confirmTitle}</ModalLayerTitle>
            <ModalLayerClose>{copy.cancel}</ModalLayerClose>
          </ModalLayerContent>
        </ModalLayer>
        <ModalLayer
          kind="popover"
          presentation="sheet"
          open={sheet}
          onOpenChange={setSheet}
        >
          <ModalLayerContent
            aria-describedby={undefined}
            className="fixed inset-x-0 bottom-0 max-h-[60%] overflow-auto rounded-t-panel bg-bg-raised"
          >
            <ModalLayerTitle className="p-4">{copy.sheetTitle}</ModalLayerTitle>
            <SheetFooter />
          </ModalLayerContent>
        </ModalLayer>
        <Surface
          kind="toast"
          open={toast}
          onOpenChange={setToast}
          label={copy.saved}
          style={{
            left: 200,
            bottom: "calc(16px + var(--overlay-bottom-inset, 0px))",
          }}
        >
          {copy.saved}
        </Surface>
      </div>
    </OverlayStack>
  );
}

export function mountDemo(container: HTMLElement): Root {
  const root = createRoot(container);
  root.render(<Demo />);
  return root;
}
