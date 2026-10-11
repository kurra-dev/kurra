import {
  useCallback,
  useContext,
  useEffect,
  useId,
  useLayoutEffect,
  useMemo,
  useRef,
  useState,
  type ComponentProps,
  type FocusEvent,
  type FormEvent,
  type ReactNode,
  type RefObject,
} from "react";

import { Button } from "@/components/button";
import { Chip } from "@/components/chip-scoped-label";
import {
  Dialog,
  DialogBody,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
  DialogTrigger,
} from "@/components/dialog";
import {
  Drawer,
  DrawerBody,
  DrawerContent,
  DrawerDescription,
  DrawerFooter,
  DrawerHeader,
  DrawerTitle,
} from "@/components/drawer";
import { Field, type FieldProps } from "@/components/field";
import {
  FormLayout,
  FormLayoutErrorSummary,
  FormLayoutFooter,
  FormLayoutGuard,
  FormLayoutHeader,
  FormLayoutScope,
  FormLayoutStatus,
  useFormGuard,
  useFormLayout,
  type FormLayoutError,
} from "@/components/form-layout";
import { Icon } from "@/components/icon";
import { InlineAlert } from "@/components/inline-alert";
import { toast } from "@/components/toast";
import { useControllableState, useMergedRef, warnOnce } from "@/hooks";
import { cn } from "@/lib/utils";

import {
  CreateEditCtx,
  CreateEditInternalsCtx,
  useCreateEditForm,
  type CreateEditFormContext,
  type CreateEditInternals,
  type FieldEntry,
} from "./create-edit-form.context";
import {
  chooseCreateEditContainer,
  hasError,
  isPromise,
  snapshotOf,
  type CreateEditContainer,
  type CreateEditMode,
  type FormErrors,
} from "./create-edit-form.logic";
import {
  useCreateEditMessages,
  type CreateEditMessages,
} from "./create-edit-form.messages";

/** Structural guard a result step registers so Escape, scrim and close can be refused (used by `secret-reveal`). */
export type ResultStepApi = {
  close: () => void;
  dismissGuard: { register: (blocks: () => boolean) => () => void };
};

export type CreateEditSuccess = { message: ReactNode };
export type CreateEditResult =
  | {
      ok: true;
      message: ReactNode;
      next?: (api: ResultStepApi) => ReactNode;
      /**
       * The step brings its own header, body and footer (as `secret-reveal` does): the dialog then shows the step
       * alone, so there is one title, one close button and one scope tag, not a dialog inside a dialog.
       */
      ownHeader?: boolean;
    }
  | { ok: false; error: { message: ReactNode; fields?: FormErrors } };

export type NavigationBlocker = {
  subscribe: (
    shouldBlock: () => boolean,
    onBlocked: (proceed: () => void, stay: () => void) => void,
  ) => () => void;
};

export type CreateEditBaseProps = Omit<
  ComponentProps<"form">,
  "onSubmit" | "noValidate" | "title" | "autoFocus" | "children"
> & {
  mode?: CreateEditMode;
  fieldCount: number;
  scope: ReactNode;
  submitLabel: string;
  validate?: (
    values: FormData,
    trigger: "blur" | "submit",
  ) => FormErrors | Promise<FormErrors>;
  onSubmit: (values: FormData) => CreateEditResult | Promise<CreateEditResult>;
  onDirtyChange?: (dirty: boolean) => void;
  navigationBlocker?: NavigationBlocker;
  unavailable?: { reason: ReactNode };
  onError?: (error: unknown) => void;
  messages?: Partial<CreateEditMessages>;
  children: ReactNode;
};

export type CreateEditDialogProps = CreateEditBaseProps & {
  open?: boolean;
  defaultOpen?: boolean;
  onOpenChange?: (open: boolean) => void;
  title: ReactNode;
  description?: ReactNode;
  trigger?: ReactNode;
  size?: "md" | "lg";
  initialFocus?: "first-field" | RefObject<HTMLElement | null>;
  onSuccess?: (result: CreateEditSuccess) => void | Promise<void>;
};

export type CreateEditPageProps = CreateEditBaseProps & {
  container?: "page" | "drawer";
  onCancel: () => void;
  onSuccess: (result: CreateEditSuccess) => void | Promise<void>;
  focusAfterSuccess?: () => HTMLElement | null;
  /** Drawer only: the drawer title (a page names itself with its own heading). */
  title?: ReactNode;
  description?: ReactNode;
};

type DistributiveOmit<T, K extends PropertyKey> = T extends unknown
  ? Omit<T, K>
  : never;
export type CreateEditFieldProps = DistributiveOmit<
  FieldProps,
  "error" | "controlId" | "status" | "validatingMessage"
> & {
  /** The `name` of the control inside: the key of `validate` errors. */
  name: string;
  controlId?: string;
};

type OkResult = Extract<CreateEditResult, { ok: true }>;
type Bridge = { requestClose: () => void };

const FOCUSABLE =
  'input:not([type="hidden"]),select,textarea,button,a[href],[tabindex]:not([tabindex="-1"])';

// The summary and guard strip sit under the header, inside the dialog's own gutters.
const overlayGutter = "mx-6 @max-cq-sm/vp:mx-4";

const isNamed = (el: EventTarget | null): el is HTMLElement =>
  el instanceof HTMLElement;

function fieldNameOf(target: EventTarget | null): string | undefined {
  if (!isNamed(target)) return undefined;
  const host = target.closest<HTMLElement>("[data-field-name]");
  if (host) return host.dataset.fieldName;
  const named = target as HTMLInputElement;
  return named.name || undefined;
}

function labelOf(el: HTMLElement | null): string {
  const label = el?.querySelector("label");
  return (label?.firstChild?.textContent ?? label?.textContent ?? "").trim();
}

/** One Field of the form, keyed by control `name`; receives its error from the form (CEF-03, G-67). */
export function CreateEditField({
  name,
  controlId,
  children,
  ...rest
}: CreateEditFieldProps) {
  const internals = useContext(CreateEditInternalsCtx);
  const form = useCreateEditForm();
  const generated = useId();
  const id = controlId ?? generated;
  const el = useRef<HTMLElement | null>(null);
  const register = internals?.register;
  useLayoutEffect(() => register?.(name, { id, el }), [register, name, id]);
  const props = {
    ...rest,
    "data-field-name": name,
    controlId: id,
    error: form.errors[name],
    ref: el,
  } as unknown as FieldProps;
  return <Field {...props}>{children}</Field>;
}

function scopeNode(scope: ReactNode, id: string): ReactNode {
  return (
    <span id={id} className="inline-flex min-w-0">
      {typeof scope === "string" ? <Chip>{scope}</Chip> : scope}
    </span>
  );
}

type CoreProps = CreateEditBaseProps & {
  frame: CreateEditContainer;
  onCancel: () => void;
  onResult: (result: OkResult) => void | Promise<void>;
  bridge?: RefObject<Bridge | null>;
  scopeChip?: ReactNode;
};

/** The recipe: one FormLayout with the guard, summary, server error, footer or action bar around caller Fields. */
/** @internal Also drawn statically by the states file (inside a `DialogSurface`). */
export function CreateEditCore({
  frame,
  mode = { kind: "create" },
  fieldCount,
  scope: _scope,
  scopeChip,
  submitLabel,
  validate,
  onSubmit,
  onDirtyChange,
  navigationBlocker,
  unavailable,
  onError,
  messages,
  children,
  bridge: bridgeProp,
  onCancel,
  onResult,
  className,
  ref,
  onInput,
  onChange,
  onFocus,
  onBlur,
  ...rest
}: CoreProps) {
  void _scope;
  const ownBridge = useRef<Bridge | null>(null);
  const bridge = bridgeProp ?? ownBridge;
  const defaultMessages = useCreateEditMessages();
  const m = useMemo(
    () => ({ ...defaultMessages, ...messages }),
    [defaultMessages, messages],
  );
  const formRef = useRef<HTMLFormElement | null>(null);
  const merged = useMergedRef<HTMLFormElement>(formRef, ref);
  const snapshot = useRef("");
  const dirtyRef = useRef(false);
  const touched = useRef(new Set<string>());
  const registry = useRef(new Map<string, FieldEntry>());
  const pendingNav = useRef<{ proceed: () => void; stay: () => void } | null>(
    null,
  );
  const [dirty, setDirty] = useState(false);
  const [clientErrors, setClientErrors] = useState<FormErrors>({});
  const [serverFields, setServerFields] = useState<FormErrors>({});
  const [layoutErrors, setLayoutErrors] = useState<FormLayoutError[]>([]);
  const [serverError, setServerError] = useState<{
    message: ReactNode;
  } | null>(null);
  const alertRef = useRef<HTMLDivElement | null>(null);
  const armAfter = useRef(new Set<string>());
  const arming = useRef(false);

  const container = chooseCreateEditContainer(fieldCount);
  useEffect(() => {
    if (!import.meta.env.DEV) return;
    if ((frame === "dialog") !== (container === "dialog")) {
      warnOnce(
        `create-edit-container:${frame}:${container}`,
        frame === "dialog"
          ? "6 or more fields belong on a page or a drawer, not in a dialog (CEF-01)."
          : "1 to 5 fields belong in a dialog, not on a page (CEF-01).",
      );
    }
  }, [frame, container]);

  // Dirty: FormData now against the snapshot at mount and after a success (CC-23(1)).
  const recompute = useCallback(() => {
    const form = formRef.current;
    if (!form) return;
    const next = snapshotOf(form) !== snapshot.current;
    dirtyRef.current = next;
    setDirty(next);
  }, []);
  const rebase = useCallback(() => {
    const form = formRef.current;
    if (form) snapshot.current = snapshotOf(form);
    dirtyRef.current = false;
    setDirty(false);
  }, []);
  useLayoutEffect(rebase, [rebase]);
  const wasDirty = useRef(false);
  useEffect(() => {
    if (wasDirty.current === dirty) return;
    wasDirty.current = dirty;
    onDirtyChange?.(dirty);
  }, [dirty, onDirtyChange]);

  const errors = useMemo<FormErrors>(() => {
    const out: Record<string, ReactNode> = { ...serverFields };
    for (const [name, value] of Object.entries(clientErrors)) {
      if (hasError(value)) out[name] = value;
    }
    return out;
  }, [clientErrors, serverFields]);

  const toLayoutErrors = useCallback((errs: FormErrors): FormLayoutError[] => {
    const form = formRef.current;
    const rows: { el: HTMLElement | null; error: FormLayoutError }[] = [];
    for (const [name, value] of Object.entries(errs)) {
      if (!hasError(value)) continue;
      const entry = registry.current.get(name);
      const el =
        entry?.el.current ??
        form?.querySelector<HTMLElement>(`[name="${CSS.escape(name)}"]`) ??
        null;
      const label = labelOf(entry?.el.current ?? null) || name;
      rows.push({
        el,
        error: {
          fieldId: entry?.id ?? el?.id ?? "",
          label,
          message: typeof value === "string" ? value : label,
        },
      });
    }
    rows.sort((a, b) => {
      if (!a.el || !b.el || a.el === b.el) return 0;
      return a.el.compareDocumentPosition(b.el) &
        Node.DOCUMENT_POSITION_FOLLOWING
        ? -1
        : 1;
    });
    return rows.map((row) => row.error);
  }, []);

  const internals = useMemo<CreateEditInternals>(
    () => ({
      register: (name, entry) => {
        registry.current.set(name, entry);
        return () => {
          if (registry.current.get(name) === entry)
            registry.current.delete(name);
        };
      },
    }),
    [],
  );

  const blocked = unavailable !== undefined;
  const editClean = mode.kind === "edit" && !dirty;
  // Permission wins over "no changes" (open question 5, CC-27).
  const primaryUnavailable =
    unavailable ?? (editClean ? { reason: m.noChangesReason } : undefined);
  const blockedRef = useRef(false);
  useEffect(() => {
    blockedRef.current = blocked || editClean;
  });

  const handleSubmit = async (event: FormEvent<HTMLFormElement>) => {
    event.preventDefault();
    if (blockedRef.current) return;
    const form = event.currentTarget;
    const values = new FormData(form);
    setServerError(null);
    setServerFields({});
    const checked = validate?.(values, "submit");
    let found: FormErrors;
    if (isPromise(checked)) {
      setLayoutErrors([]);
      found = (await checked) ?? {};
    } else found = checked ?? {};
    setClientErrors(found);
    const list = toLayoutErrors(found);
    setLayoutErrors(list);
    if (Object.values(found).some(hasError)) return;

    const result = await onSubmit(values);
    if (!result.ok) {
      setServerError({ message: result.error.message });
      setServerFields(result.error.fields ?? {});
      return;
    }
    // CEF-09: a success is reversible nowhere; the snapshot moves so the guard never fires after it.
    rebase();
    await onResult(result);
  };

  useEffect(() => {
    if (serverError) alertRef.current?.focus();
  }, [serverError]);

  // Async blur results arrive after the Field's own blur: re-emit a focusout once so the Field arms (FLD-04).
  useEffect(() => {
    for (const name of armAfter.current) {
      const entry = registry.current.get(name);
      if (!entry || !hasError(errors[name])) continue;
      const control = entry.el.current?.querySelector<HTMLElement>(FOCUSABLE);
      if (control && control !== document.activeElement) {
        arming.current = true;
        control.dispatchEvent(
          new FocusEvent("focusout", { bubbles: true, relatedTarget: null }),
        );
        arming.current = false;
      }
    }
    armAfter.current.clear();
  }, [errors]);

  const markEdited = (target: EventTarget | null) => {
    const name = fieldNameOf(target);
    if (!name) return;
    touched.current.add(name);
    setServerFields((prev) => {
      if (!(name in prev)) return prev;
      const { [name]: _drop, ...next } = prev;
      void _drop;
      return next;
    });
  };
  const handleEdit = (event: FormEvent<HTMLFormElement>) => {
    markEdited(event.target);
    recompute();
  };
  const handleFocus = (event: FocusEvent<HTMLFormElement>) => {
    onFocus?.(event);
    // Baseline again while pristine: widgets that fill a hidden control after mount (Select) settle first.
    if (!dirtyRef.current) rebase();
  };
  const handleBlur = (event: FocusEvent<HTMLFormElement>) => {
    onBlur?.(event);
    if (arming.current) return;
    const name = fieldNameOf(event.target);
    if (!name || !validate || !touched.current.has(name)) return;
    const form = formRef.current;
    if (!form) return;
    const apply = (found: FormErrors) => {
      setClientErrors((prev) => ({ ...prev, [name]: found[name] }));
    };
    const checked = validate(new FormData(form), "blur");
    if (isPromise(checked)) {
      void checked.then((found) => {
        armAfter.current.add(name);
        apply(found);
      });
    } else apply(checked);
  };

  const context = useMemo<CreateEditFormContext>(
    () => ({
      dirty,
      errors,
      submitting: false,
      focusField: (name) => {
        const entry = registry.current.get(name);
        entry?.el.current?.querySelector<HTMLElement>(FOCUSABLE)?.focus();
      },
    }),
    [dirty, errors],
  );

  const handleCancel = useCallback(() => {
    const nav = pendingNav.current;
    if (nav) {
      pendingNav.current = null;
      nav.proceed();
      return;
    }
    onCancel();
  }, [onCancel]);

  const overlay = frame !== "page";
  const layoutMessages = useMemo(
    () => ({
      errorSummaryTitle: m.errorSummaryTitle,
      guardTitle: m.guardPrompt,
      guardDescription: m.guardDescription,
      keepEditing: m.keepEditingLabel,
      discard: m.discardLabel,
    }),
    [m],
  );

  return (
    <CreateEditCtx value={context}>
      <CreateEditInternalsCtx value={internals}>
        <FormLayout
          {...rest}
          ref={merged}
          scoped={false}
          guard="external"
          dirty={dirty}
          errors={layoutErrors}
          messages={layoutMessages}
          onSubmit={handleSubmit}
          onCancel={handleCancel}
          onError={onError}
          onInput={(event) => {
            onInput?.(event);
            handleEdit(event);
          }}
          onChange={(event) => {
            onChange?.(event);
            handleEdit(event);
          }}
          onFocus={handleFocus}
          onBlur={handleBlur}
          data-variant={frame}
          className={cn(
            overlay && "min-h-0 flex-1 max-w-none gap-0",
            !overlay && "max-w-form",
            className,
          )}
        >
          {overlay ? null : (
            <FormLayoutHeader>
              <FormLayoutScope>{scopeChip}</FormLayoutScope>
            </FormLayoutHeader>
          )}
          <FormLayoutErrorSummary
            className={cn(overlay && cn(overlayGutter, "mb-4"))}
          />
          <Inner
            frame={frame}
            m={m}
            dirty={dirty}
            serverError={serverError}
            alertRef={alertRef}
            submitLabel={submitLabel}
            primaryUnavailable={primaryUnavailable}
          >
            {children}
          </Inner>
          <GuardBridge
            bridge={bridge}
            navigationBlocker={navigationBlocker}
            dirtyRef={dirtyRef}
            pendingNav={pendingNav}
          />
        </FormLayout>
      </CreateEditInternalsCtx>
    </CreateEditCtx>
  );
}

type InnerProps = {
  frame: CreateEditContainer;
  m: CreateEditMessages;
  dirty: boolean;
  serverError: { message: ReactNode } | null;
  alertRef: RefObject<HTMLDivElement | null>;
  submitLabel: string;
  primaryUnavailable: { reason: ReactNode } | undefined;
  children: ReactNode;
};

function Inner({
  frame,
  m,
  dirty,
  serverError,
  alertRef,
  submitLabel,
  primaryUnavailable,
  children,
}: InnerProps) {
  const guard = useFormGuard();
  const { submitting } = useFormLayout();
  const alert = serverError ? (
    <InlineAlert
      key={String(serverError.message)}
      ref={alertRef}
      tone="error"
      insertion="after-action"
      data-slot="create-edit-server-error"
    >
      {serverError.message}
    </InlineAlert>
  ) : null;
  const cancel = (
    <Button type="button" onClick={guard.requestCancel}>
      {m.cancelLabel}
    </Button>
  );
  const primary = (
    <Button
      type="submit"
      variant="primary"
      loading={submitting}
      unavailable={primaryUnavailable}
    >
      {submitLabel}
    </Button>
  );

  if (frame === "page") {
    return (
      <>
        {alert}
        {children}
        <FormLayoutFooter
          sticky
          // CEF section 11: under 480 the bar stacks, primary on top, full width (form-layout stacks under 360).
          className="@max-cq-sm/vp:flex-col-reverse @max-cq-xs/vp:flex-col-reverse @max-cq-sm/vp:*:w-full @max-cq-sm/vp:*:mr-0"
        >
          {dirty ? (
            <FormLayoutStatus className="flex items-center gap-pill-header">
              <Icon name="edit" size={16} />
              {m.unsavedChanges}
            </FormLayoutStatus>
          ) : null}
          {cancel}
          {primary}
        </FormLayoutFooter>
        <PageGuardDialog m={m} />
      </>
    );
  }
  const Body = frame === "dialog" ? DialogBody : DrawerBody;
  const Footer = frame === "dialog" ? DialogFooter : DrawerFooter;
  return (
    // `contents!`: form-layout hides every direct child of an overlay form while guarding; here the body stays
    // mounted (inert) and only the footer swaps for the strip (open question 1, D-20).
    <div data-slot="create-edit-frame" className="contents!">
      <Body inert={guard.guarding} className="min-h-0">
        {alert}
        {children}
      </Body>
      {guard.guarding ? (
        <FormLayoutGuard
          data-slot="create-edit-guard"
          className={cn(overlayGutter, "mb-6 @max-cq-sm/vp:mb-4")}
        />
      ) : (
        <Footer>
          {cancel}
          {primary}
        </Footer>
      )}
    </div>
  );
}

/** Page guard: one Dialog with the two actions (CEF-07). Dialogs and drawers use the inline strip instead. */
function PageGuardDialog({ m }: { m: CreateEditMessages }) {
  const { guarding, keepEditing, discard } = useFormGuard();
  return (
    <Dialog
      open={guarding}
      onOpenChange={(open) => {
        if (!open) keepEditing();
      }}
    >
      <DialogContent size="sm" initialFocus="primary">
        <DialogHeader>
          <DialogTitle>{m.guardPrompt}</DialogTitle>
          <DialogDescription>{m.guardDescription}</DialogDescription>
        </DialogHeader>
        <DialogFooter>
          <Button type="button" onClick={discard}>
            {m.discardLabel}
          </Button>
          <Button type="button" variant="primary" onClick={keepEditing}>
            {m.keepEditingLabel}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}

/** Feeds the overlay's close requests and the router adapter into the form's guard (CEF-06). */
function GuardBridge({
  bridge,
  navigationBlocker,
  dirtyRef,
  pendingNav,
}: {
  bridge: RefObject<Bridge | null>;
  navigationBlocker: NavigationBlocker | undefined;
  dirtyRef: RefObject<boolean>;
  pendingNav: RefObject<{ proceed: () => void; stay: () => void } | null>;
}) {
  const guard = useFormGuard();
  const guardRef = useRef(guard);
  guardRef.current = guard;
  useEffect(() => {
    bridge.current = { requestClose: () => guardRef.current.requestCancel() };
    return () => {
      bridge.current = null;
    };
  }, [bridge]);
  useEffect(() => {
    if (!navigationBlocker) return;
    return navigationBlocker.subscribe(
      () => dirtyRef.current,
      (proceed, stay) => {
        if (guardRef.current.guarding) {
          stay();
          return;
        }
        pendingNav.current = { proceed, stay };
        guardRef.current.requestCancel();
      },
    );
  }, [navigationBlocker, dirtyRef, pendingNav]);
  // Keep editing after a blocked navigation: stay.
  useEffect(() => {
    if (guard.guarding) return;
    const nav = pendingNav.current;
    if (!nav) return;
    pendingNav.current = null;
    nav.stay();
  }, [guard.guarding, pendingNav]);
  return null;
}

/** Dialog form for 1 to 5 fields (CEF-01). */
export function CreateEditDialog({
  open,
  defaultOpen,
  onOpenChange,
  title,
  description,
  trigger,
  size = "md",
  initialFocus = "first-field",
  onSuccess,
  scope,
  ...core
}: CreateEditDialogProps) {
  const [isOpen, setOpen] = useControllableState<boolean>({
    value: open,
    defaultValue: defaultOpen,
    fallback: false,
    onChange: onOpenChange,
    // eslint-disable-next-line lingui/no-unlocalized-strings -- developer-facing name in a console warning
    name: "CreateEditDialog open",
  });
  const bridge = useRef<Bridge | null>(null);
  const blockers = useRef(new Set<() => boolean>());
  const [step, setStep] = useState<ReactNode>(null);
  const [ownHeader, setOwnHeader] = useState(false);
  const scopeId = useId();
  const descId = useId();

  const close = useCallback(() => setOpen(false), [setOpen]);
  const requestOpenChange = (next: boolean) => {
    if (next) {
      setOpen(true);
      return;
    }
    for (const blocks of blockers.current) if (blocks()) return;
    if (bridge.current) bridge.current.requestClose();
    else close();
  };

  useEffect(() => {
    if (isOpen) return;
    setStep(null);
    setOwnHeader(false);
    blockers.current.clear();
  }, [isOpen]);

  const api = useMemo<ResultStepApi>(
    () => ({
      close,
      dismissGuard: {
        register: (blocks) => {
          blockers.current.add(blocks);
          return () => {
            blockers.current.delete(blocks);
          };
        },
      },
    }),
    [close],
  );

  const onResult = async (result: OkResult) => {
    toast({ tone: "success", message: result.message });
    await onSuccess?.({ message: result.message });
    if (result.next) {
      setOwnHeader(result.ownHeader === true);
      setStep(result.next(api));
    } else close();
  };

  const describedBy = [scopeId, description ? descId : null]
    .filter(Boolean)
    .join(" ");

  return (
    <Dialog open={isOpen} onOpenChange={requestOpenChange}>
      {trigger ? <DialogTrigger asChild>{trigger}</DialogTrigger> : null}
      <DialogContent
        size={size}
        initialFocus={initialFocus}
        data-slot="create-edit-dialog"
        aria-describedby={step && ownHeader ? undefined : describedBy}
      >
        {step && ownHeader ? null : (
          <DialogHeader scope={scopeNode(scope, scopeId)}>
            <DialogTitle>{title}</DialogTitle>
            {description ? (
              <DialogDescription id={descId}>{description}</DialogDescription>
            ) : null}
          </DialogHeader>
        )}
        {step ? (
          ownHeader ? (
            step
          ) : (
            <DialogBody>{step}</DialogBody>
          )
        ) : (
          <CreateEditCore
            {...core}
            scope={scope}
            frame="dialog"
            bridge={bridge}
            onCancel={close}
            onResult={onResult}
          />
        )}
      </DialogContent>
    </Dialog>
  );
}

/** Page form for 6 or more fields (CEF-01); `container="drawer"` when the list must stay visible. */
export function CreateEditPage({
  container = "page",
  onCancel,
  onSuccess,
  focusAfterSuccess,
  title,
  description,
  scope,
  ...core
}: CreateEditPageProps) {
  const bridge = useRef<Bridge | null>(null);
  const scopeId = useId();
  const onResult = async (result: OkResult) => {
    toast({ tone: "success", message: result.message });
    await onSuccess({ message: result.message });
    focusAfterSuccess?.()?.focus();
  };
  const chip = scopeNode(scope, scopeId);
  if (container === "drawer") {
    return (
      <Drawer
        open
        onOpenChange={(next) => {
          if (next) return;
          bridge.current?.requestClose();
        }}
      >
        <DrawerContent
          data-slot="create-edit-drawer"
          aria-describedby={scopeId}
        >
          <DrawerHeader scope={chip}>
            <DrawerTitle>{title}</DrawerTitle>
            {description ? (
              <DrawerDescription>{description}</DrawerDescription>
            ) : null}
          </DrawerHeader>
          <CreateEditCore
            {...core}
            scope={scope}
            frame="drawer"
            bridge={bridge}
            onCancel={onCancel}
            onResult={onResult}
          />
        </DrawerContent>
      </Drawer>
    );
  }
  return (
    <CreateEditCore
      {...core}
      scope={scope}
      scopeChip={chip}
      frame="page"
      bridge={bridge}
      onCancel={onCancel}
      onResult={onResult}
    />
  );
}
