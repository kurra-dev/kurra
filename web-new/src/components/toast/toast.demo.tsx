/* eslint-disable lingui/no-unlocalized-strings -- gallery demo with sample content, not product copy */
import { useEffect, useRef, useState } from "react";

import { Button } from "../button";
import {
  ModalLayer,
  ModalLayerClose,
  ModalLayerContent,
  ModalLayerTitle,
  useOverlayBottomInset,
} from "../overlay-stack";
import { ToastName, ToastProvider } from "./toast";
import { useToast } from "./toast.context";
import {
  createToastStore,
  type ToastApi,
  type ToastStore,
} from "./toast.store";

const approved = (
  <>
    Approved <ToastName>lodash-es 4.17.22</ToastName>
  </>
);
const blocked = (
  <>
    Blocked <ToastName>event-stream 3.3.6</ToastName>
  </>
);
const copied = (
  <>
    Copied token prefix <ToastName>kt_3f9a</ToastName>
  </>
);
const undo = { label: "Undo", onSelect: () => undefined };

declare global {
  interface Window {
    __toast?: ToastApi;
    __toastStore?: ToastStore;
  }
}

function SheetFooter() {
  const ref = useRef<HTMLDivElement>(null);
  useOverlayBottomInset(ref);
  return (
    <div
      ref={ref}
      className="fixed inset-x-0 bottom-0 z-dialog h-16 bg-bg-raised p-4 text-small text-fg-default"
    >
      Sheet footer
    </div>
  );
}

function LiveInner() {
  const api = useToast();
  const [dialog, setDialog] = useState(false);
  const [footer, setFooter] = useState(false);
  useEffect(() => {
    window.__toast = api;
    return () => {
      delete window.__toast;
    };
  }, [api]);
  return (
    <div className="grid gap-3 p-4">
      <div className="flex flex-wrap gap-2">
        <Button onClick={() => setDialog(true)}>Open dialog</Button>
        <Button onClick={() => setFooter((f) => !f)}>
          Toggle sheet footer
        </Button>
        <Button onClick={() => void api.success(approved)}>Show success</Button>
        <Button onClick={() => void api.info(copied)}>Show info</Button>
        <Button onClick={() => void api.success(blocked, { action: undo })}>
          Show Undo
        </Button>
        <Button
          onClick={() => void api.error("Could not refresh the Activity feed.")}
        >
          Show error
        </Button>
        <Button
          onClick={() =>
            void api.success(
              "Approved 12 versions of lodash-es across the npm and PyPI upstreams",
            )
          }
        >
          Show long message
        </Button>
      </div>
      <ModalLayer kind="dialog" open={dialog} onOpenChange={setDialog}>
        <ModalLayerContent
          aria-describedby={undefined}
          className="fixed top-1/3 left-1/2 w-dialog-sm -translate-x-1/2 rounded-dialog border border-border-default bg-bg-raised p-4 text-fg-default shadow-dialog"
        >
          <ModalLayerTitle>Add upstream</ModalLayerTitle>
          <ModalLayerClose>Close dialog</ModalLayerClose>
        </ModalLayerContent>
      </ModalLayer>
      {footer ? <SheetFooter /> : null}
    </div>
  );
}

/** Interactive host for the browser cases; the specimen has no matching cell. */
export function Live() {
  const [store] = useState(createToastStore);
  useEffect(() => {
    window.__toastStore = store;
    return () => {
      delete window.__toastStore;
    };
  }, [store]);
  return (
    <ToastProvider store={store}>
      <LiveInner />
    </ToastProvider>
  );
}
