import {
  useCallback,
  useEffect,
  useId,
  useLayoutEffect,
  useMemo,
  useRef,
  useState,
  type ChangeEvent,
  type ComponentProps,
  type CSSProperties,
  type DragEvent,
  type KeyboardEvent,
  type MouseEvent,
  type ReactNode,
  type Ref,
} from "react";

import { buttonVariants } from "@/components/button";
import { Icon } from "@/components/icon";
import { IconButton } from "@/components/icon-button";
import { ProgressBar } from "@/components/progress-meter";
import {
  Tooltip,
  TooltipContent,
  TooltipTrigger,
  UnavailableTooltip,
} from "@/components/tooltip";
import {
  truncateMiddle,
  useAnnounce,
  useControllableState,
  useMergedRef,
  useUnavailable,
  warnOnce,
} from "@/hooks";
import type { Unavailable } from "@/lib/types";
import { cn } from "@/lib/utils";

import { formatFileSize } from "./file-upload.format";
import {
  useFileUploadMessages,
  type FileUploadMessages,
} from "./file-upload.messages";
import { fileUploadVariants, zoneVariants } from "./file-upload.variants";

export type UploadFile = { id: string; file: File };

export type UploadProgress =
  | { status: "uploading"; progress: number }
  | { status: "done" }
  | { status: "error"; message: ReactNode };

export type FileRejection = {
  id: string;
  name: string;
  size: number;
  reason: "type" | "size" | "count";
  message: string;
};

const MAX_FILES = 20;
const NAME_MAX = 40;
const LONG_JOB_MS = 10_000;
const ANNOUNCE_NAME_MAX = 60;

type FileUploadBase = Omit<
  ComponentProps<"input">,
  | "type"
  | "value"
  | "defaultValue"
  | "accept"
  | "multiple"
  | "size"
  | "className"
  | "style"
  | "children"
  | "ref"
  | "onChange"
  | "capture"
  | "required"
  | "disabled"
> & {
  accept: readonly string[];
  maxSize: number;
  required?: boolean;
  disabled?: boolean;
  unavailable?: Unavailable;
  files?: readonly UploadFile[];
  defaultFiles?: readonly UploadFile[];
  onFilesChange?: (files: readonly UploadFile[]) => void;
  uploads?: Readonly<Record<string, UploadProgress>>;
  onCancelUpload?: (id: string) => void;
  onRetryUpload?: (id: string) => void;
  onReject?: (rejections: readonly FileRejection[]) => void;
  longJobNotice?: ReactNode;
  messages?: Partial<FileUploadMessages>;
  className?: string;
  style?: CSSProperties;
  ref?: Ref<HTMLInputElement>;
};

export type FileUploadProps = FileUploadBase &
  (
    | { variant?: "zone"; maxFiles?: number }
    | { variant: "compact"; maxFiles?: never }
  );

type Rejected = FileRejection;
type FocusRequest =
  { kind: "row"; id: string } | { kind: "after-remove"; index: number };

let counter = 0;
const nextId = (prefix: string) => `${prefix}-${++counter}`;

const extensionOf = (name: string) => {
  const dot = name.lastIndexOf(".");
  return dot < 0 ? "" : name.slice(dot).toLowerCase();
};
const shortName = (name: string) => truncateMiddle(name, ANNOUNCE_NAME_MAX);

function syncInputFiles(input: HTMLInputElement | null, list: readonly File[]) {
  if (!input || typeof DataTransfer === "undefined") return;
  const transfer = new DataTransfer();
  for (const file of list) transfer.items.add(file);
  input.files = transfer.files;
}

export function FileUpload(props: FileUploadProps) {
  const {
    variant = "zone",
    accept,
    maxSize,
    maxFiles: maxFilesProp,
    files: filesProp,
    defaultFiles,
    onFilesChange,
    uploads = {},
    onCancelUpload,
    onRetryUpload,
    onReject,
    longJobNotice,
    messages: overrides,
    unavailable,
    disabled = false,
    required,
    className,
    style,
    ref,
    "aria-label": ariaLabel,
    "aria-labelledby": ariaLabelledby,
    ...rest
  } = props as FileUploadProps & { maxFiles?: number };
  const m = { ...useFileUploadMessages(), ...overrides };
  const announce = useAnnounce();
  const inputRef = useRef<HTMLInputElement>(null);
  const merged = useMergedRef<HTMLInputElement>(inputRef, ref);
  const { attrs, block, reason } = useUnavailable(
    disabled ? undefined : unavailable,
    disabled,
  );
  const off = disabled || attrs["aria-disabled"] === true;
  const compact = variant === "compact";

  const maxFiles = compact ? 1 : Math.min(maxFilesProp ?? MAX_FILES, MAX_FILES);
  useEffect(() => {
    if ((maxFilesProp ?? 0) > MAX_FILES) {
      warnOnce(
        "file-upload-max",
        `maxFiles is capped at ${MAX_FILES} (UPL-09).`,
      );
    }
  }, [maxFilesProp]);

  const [accepted, setAccepted] = useControllableState<readonly UploadFile[]>({
    value: filesProp,
    defaultValue: defaultFiles,
    fallback: [],
    onChange: onFilesChange,
    // eslint-disable-next-line lingui/no-unlocalized-strings -- developer-facing name in a console warning
    name: "FileUpload files",
  });
  const [rejected, setRejected] = useState<readonly Rejected[]>([]);
  const [dragging, setDragging] = useState(false);
  const rowRefs = useRef(new Map<string, HTMLLIElement>());
  const focusRequest = useRef<FocusRequest | null>(null);
  const [focusTick, setFocusTick] = useState(0);
  const listId = useId();

  // input.files mirrors the accepted files so a form submits File objects (CC-25).
  useEffect(() => {
    syncInputFiles(
      inputRef.current,
      accepted.map((entry) => entry.file),
    );
  }, [accepted]);

  const process = useCallback(
    (incoming: readonly File[]) => {
      if (incoming.length === 0) return;
      const okTypes = accept.map((ext) => ext.toLowerCase());
      let room = maxFiles - accepted.length;
      const next: UploadFile[] = compact ? [] : [...accepted];
      if (compact) room = 1;
      const added: UploadFile[] = [];
      const refused: Rejected[] = [];
      for (const file of incoming) {
        const base = { id: nextId("rej"), name: file.name, size: file.size };
        if (!okTypes.includes(extensionOf(file.name))) {
          refused.push({
            ...base,
            reason: "type",
            message: m.fileWrongType(accept),
          });
        } else if (file.size > maxSize) {
          refused.push({
            ...base,
            reason: "size",
            message: m.fileTooLarge(
              formatFileSize(file.size),
              formatFileSize(maxSize),
            ),
          });
        } else if (room - added.length <= 0) {
          refused.push({
            ...base,
            reason: "count",
            message: m.tooManyFiles(maxFiles),
          });
        } else {
          added.push({ id: nextId("file"), file });
        }
      }
      if (added.length > 0) {
        setAccepted([...next, ...added]);
        for (const entry of added) {
          announce(m.addedAnnouncement(shortName(entry.file.name)), {
            politeness: "polite",
            key: `file-upload:${entry.id}:added`,
          });
        }
      }
      syncInputFiles(
        inputRef.current,
        [...next, ...added].map((entry) => entry.file),
      );
      if (refused.length > 0) {
        setRejected((prev) => [...prev, ...refused]);
        const first = refused[0];
        if (first) {
          focusRequest.current = { kind: "row", id: first.id };
          setFocusTick((n) => n + 1);
        }
        for (const item of refused) {
          announce(m.failedAnnouncement(shortName(item.name), item.message), {
            politeness: "polite",
            key: `file-upload:${item.id}:failed`,
          });
        }
        onReject?.(refused);
      }
    },
    // eslint-disable-next-line react-hooks/exhaustive-deps -- m is rebuilt each render from stable inputs
    [
      accept,
      maxSize,
      maxFiles,
      accepted,
      compact,
      setAccepted,
      announce,
      onReject,
    ],
  );

  const handleChange = (event: ChangeEvent<HTMLInputElement>) => {
    process(Array.from(event.currentTarget.files ?? []));
  };

  const dragEvents = {
    onDragEnter: (event: DragEvent<HTMLElement>) => {
      if (event.defaultPrevented || off) return;
      event.preventDefault();
      setDragging(true);
    },
    onDragOver: (event: DragEvent<HTMLElement>) => {
      if (event.defaultPrevented || off) return;
      event.preventDefault();
      setDragging(true);
    },
    onDragLeave: (event: DragEvent<HTMLElement>) => {
      if (event.defaultPrevented) return;
      const next = event.relatedTarget as Node | null;
      if (next && event.currentTarget.contains(next)) return;
      setDragging(false);
    },
    onDrop: (event: DragEvent<HTMLElement>) => {
      if (event.defaultPrevented) return;
      event.preventDefault();
      setDragging(false);
      if (off) return;
      process(Array.from(event.dataTransfer.files));
    },
  };

  const removeAccepted = (id: string) => {
    const index = accepted.findIndex((entry) => entry.id === id);
    if (index < 0) return;
    setAccepted(accepted.filter((entry) => entry.id !== id));
    focusRequest.current = { kind: "after-remove", index };
    setFocusTick((n) => n + 1);
  };
  const removeRejected = (id: string) => {
    const index = accepted.length + rejected.findIndex((r) => r.id === id);
    setRejected(rejected.filter((item) => item.id !== id));
    focusRequest.current = { kind: "after-remove", index };
    setFocusTick((n) => n + 1);
  };

  useLayoutEffect(() => {
    const request = focusRequest.current;
    if (!request) return;
    focusRequest.current = null;
    if (request.kind === "row") {
      rowRefs.current.get(request.id)?.focus();
      return;
    }
    const rows = Array.from(
      inputRef.current
        ?.closest('[data-slot="file-upload"]')
        ?.querySelectorAll<HTMLElement>(
          '[data-slot="file-upload-item"] [data-action="remove"]',
        ) ?? [],
    );
    const target = rows[request.index] ?? rows[request.index - 1];
    (target ?? inputRef.current)?.focus();
  }, [focusTick]);

  // A row uploading longer than 10 seconds shows the long-job notice (UPL-04).
  const [long, setLong] = useState<ReadonlySet<string>>(() => new Set());
  const timers = useRef(new Map<string, ReturnType<typeof setTimeout>>());
  useEffect(() => {
    const live = new Set<string>();
    for (const [id, state] of Object.entries(uploads)) {
      if (state.status !== "uploading") continue;
      live.add(id);
      if (!timers.current.has(id)) {
        timers.current.set(
          id,
          setTimeout(
            () => setLong((prev) => new Set(prev).add(id)),
            LONG_JOB_MS,
          ),
        );
      }
    }
    for (const [id, timer] of timers.current) {
      if (live.has(id)) continue;
      clearTimeout(timer);
      timers.current.delete(id);
      setLong((prev) => {
        if (!prev.has(id)) return prev;
        const copy = new Set(prev);
        copy.delete(id);
        return copy;
      });
    }
  }, [uploads]);
  useEffect(
    () => () => {
      for (const timer of timers.current.values()) clearTimeout(timer);
    },
    [],
  );

  // Uploaded and failed announcements fire on a status change, never on mount (UPL-06).
  const seen = useRef<Record<string, string | undefined>>(
    Object.fromEntries(Object.entries(uploads).map(([k, v]) => [k, v.status])),
  );
  useEffect(() => {
    for (const [id, state] of Object.entries(uploads)) {
      if (seen.current[id] === state.status) continue;
      seen.current[id] = state.status;
      const entry = accepted.find((item) => item.id === id);
      if (!entry) continue;
      const name = shortName(entry.file.name);
      if (state.status === "done") {
        announce(m.uploadedAnnouncement(name), {
          politeness: "polite",
          key: `file-upload:${id}:done`,
        });
      } else if (state.status === "error") {
        const text =
          typeof state.message === "string" ? state.message : m.uploadFailed;
        announce(m.failedAnnouncement(name, text), {
          politeness: "polite",
          key: `file-upload:${id}:failed`,
        });
      }
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps -- announce on a status change only
  }, [uploads]);

  const zoneName =
    ariaLabelledby === undefined
      ? { "aria-label": ariaLabel ?? m.zoneLabel }
      : {};
  const input = (
    <input
      {...rest}
      {...zoneName}
      {...(ariaLabelledby !== undefined
        ? { "aria-labelledby": ariaLabelledby }
        : {})}
      {...attrs}
      ref={merged}
      type="file"
      data-slot="file-upload-input"
      accept={accept.join(",")}
      multiple={maxFiles > 1}
      disabled={disabled}
      {...(required !== undefined ? { required } : {})}
      onChange={handleChange}
      onClick={(event) => {
        rest.onClick?.(event);
        if (event.defaultPrevented) return;
        block(event);
      }}
      className={cn(
        "absolute inset-0 size-full cursor-pointer opacity-0 aria-disabled:cursor-not-allowed disabled:cursor-not-allowed",
      )}
    />
  );
  const control =
    reason !== undefined ? (
      <UnavailableTooltip reason={reason}>{input}</UnavailableTooltip>
    ) : (
      input
    );

  const rows = useMemo(
    () => [
      ...accepted.map((entry) => ({ kind: "file" as const, entry })),
      ...rejected.map((item) => ({ kind: "rejected" as const, item })),
    ],
    [accepted, rejected],
  );

  const constraintText = m.constraint({ accept, maxSize });
  const setRow = (id: string) => (node: HTMLLIElement | null) => {
    if (node) rowRefs.current.set(id, node);
    else rowRefs.current.delete(id);
  };

  return (
    <div
      data-slot="file-upload"
      data-variant={variant}
      {...(dragging ? { "data-dragging": "" } : {})}
      {...(attrs["data-disabled"] !== undefined ? { "data-disabled": "" } : {})}
      {...(attrs["data-unavailable"] !== undefined
        ? { "data-unavailable": "" }
        : {})}
      className={cn(fileUploadVariants({ variant }), className)}
      style={style}
    >
      <label
        data-slot="file-upload-zone"
        aria-disabled={off ? true : undefined}
        onClick={(event: MouseEvent<HTMLLabelElement>) => {
          if (off || attrs["aria-disabled"]) event.preventDefault();
        }}
        {...dragEvents}
        className={cn(
          zoneVariants({ variant }),
          compact &&
            buttonVariants({ variant: "secondary" }) +
              " w-auto self-start justify-self-start",
        )}
      >
        {control}
        {compact ? (
          <span data-slot="file-upload-browse" aria-hidden="true">
            {m.browseLabel}
          </span>
        ) : (
          <>
            <span
              aria-hidden="true"
              className={cn(
                "flex pointer-coarse:hidden",
                dragging && "text-brand",
                off && "text-fg-disabled",
              )}
            >
              <Icon
                name={attrs["aria-disabled"] ? "lock" : "upload"}
                size={20}
              />
            </span>
            <span
              data-slot="file-upload-instruction"
              className="grid pointer-coarse:hidden @max-[480px]/vp:hidden"
            >
              <span
                className={cn(
                  "col-start-1 row-start-1",
                  dragging ? "text-body-strong" : "text-body",
                )}
              >
                {dragging ? m.dragOverLabel : m.dropLabel}
              </span>
              <span
                aria-hidden="true"
                className={cn(
                  "invisible col-start-1 row-start-1",
                  dragging ? "text-body" : "text-body-strong",
                )}
              >
                {dragging ? m.dropLabel : m.dragOverLabel}
              </span>
            </span>
            <span
              data-slot="file-upload-browse"
              aria-hidden="true"
              className={cn(
                buttonVariants({ variant: "secondary" }),
                "pointer-events-none relative pointer-coarse:h-[var(--control-h)] pointer-coarse:w-full",
                off &&
                  "border-dashed border-border-disabled bg-bg-disabled text-fg-disabled",
              )}
            >
              {m.browseLabel}
            </span>
          </>
        )}
        {compact ? null : (
          <p
            data-slot="file-upload-constraint"
            className={cn(
              "m-0 text-small text-fg-muted",
              off && "text-fg-disabled",
            )}
          >
            {constraintText}
          </p>
        )}
      </label>
      {compact ? (
        <p
          data-slot="file-upload-constraint"
          className="m-0 text-small text-fg-muted"
        >
          {constraintText}
        </p>
      ) : null}
      {rows.length > 0 ? (
        <ul
          id={listId}
          data-slot="file-upload-list"
          aria-label={m.listLabel}
          className="m-0 grid max-h-96 list-none gap-2 overflow-y-auto p-0"
        >
          {rows.map((row) =>
            row.kind === "file" ? (
              <FileRow
                key={row.entry.id}
                refCallback={setRow(row.entry.id)}
                id={row.entry.id}
                name={row.entry.file.name}
                size={row.entry.file.size}
                upload={uploads[row.entry.id]}
                long={long.has(row.entry.id)}
                longJobNotice={longJobNotice}
                messages={m}
                onRemove={() => removeAccepted(row.entry.id)}
                onCancel={onCancelUpload}
                onRetry={onRetryUpload}
              />
            ) : (
              <FileRow
                key={row.item.id}
                refCallback={setRow(row.item.id)}
                id={row.item.id}
                name={row.item.name}
                size={row.item.size}
                rejection={row.item.message}
                messages={m}
                onRemove={() => removeRejected(row.item.id)}
              />
            ),
          )}
        </ul>
      ) : null}
    </div>
  );
}

type RowProps = {
  id: string;
  name: string;
  size: number;
  upload?: UploadProgress | undefined;
  rejection?: string;
  long?: boolean;
  longJobNotice?: ReactNode;
  messages: FileUploadMessages;
  refCallback: (node: HTMLLIElement | null) => void;
  onRemove: () => void;
  onCancel?: ((id: string) => void) | undefined;
  onRetry?: ((id: string) => void) | undefined;
};

function FileName({ name }: { name: string }) {
  const long = Array.from(name).length > NAME_MAX;
  const text = (
    <span
      data-slot="file-upload-name"
      {...(long ? { tabIndex: 0 } : {})}
      className="focus-ring min-w-0 truncate text-mono"
    >
      {long ? truncateMiddle(name, NAME_MAX) : name}
    </span>
  );
  if (!long) return text;
  return (
    <Tooltip kind="explanation">
      <TooltipTrigger>{text}</TooltipTrigger>
      <TooltipContent mono>{name}</TooltipContent>
    </Tooltip>
  );
}

function FileRow({
  id,
  name,
  size,
  upload,
  rejection,
  long,
  longJobNotice,
  messages: m,
  refCallback,
  onRemove,
  onCancel,
  onRetry,
}: RowProps) {
  const failed = upload?.status === "error";
  const invalid = rejection !== undefined || failed;
  const uploading = upload?.status === "uploading";
  const done = upload?.status === "done";
  const sizeText = formatFileSize(size);
  const state = uploading ? "loading" : done ? "complete" : undefined;

  const onKeyDown = (event: KeyboardEvent<HTMLLIElement>) => {
    if (event.key !== "Delete" || event.defaultPrevented) return;
    if (uploading || done) return;
    const target = event.target as HTMLElement;
    if (
      target.closest('[data-action="remove"]') ||
      target.matches('[data-slot="file-upload-name"]')
    ) {
      event.preventDefault();
      onRemove();
    }
  };

  const errorText =
    rejection !== undefined
      ? rejection
      : upload?.status === "error"
        ? upload.message
        : null;

  return (
    <li
      ref={refCallback}
      tabIndex={-1}
      data-slot="file-upload-item"
      {...(state ? { "data-state": state } : {})}
      {...(invalid ? { "data-invalid": "" } : {})}
      onKeyDown={onKeyDown}
      className={cn(
        "focus-ring-inset grid min-h-row w-full max-w-form grid-cols-[auto_1fr_auto_auto] items-center gap-3 rounded-control border border-border-default bg-bg-surface px-3 py-2 text-body",
        "@max-[480px]/x-file-upload:grid-cols-[auto_1fr_auto]",
        invalid && "border-verdict-block",
      )}
    >
      <span
        className={cn(
          "flex",
          invalid && "text-verdict-block",
          done && "text-verdict-allow",
        )}
      >
        <Icon
          name={invalid ? "warning" : done ? "check" : "package"}
          size={16}
        />
      </span>
      <FileName name={name} />
      {uploading ? (
        <span className="relative w-30 @max-[480px]/x-file-upload:col-[2/-1] @max-[480px]/x-file-upload:w-full">
          <ProgressBar
            label={m.uploadingLabel(shortName(name))}
            max={100}
            value={upload.progress}
            className="min-w-0 [&_[data-slot=progress-row]]:sr-only [&_[data-slot=progress-status]]:hidden [&_[data-slot=progress-track]]:box-border [&_[data-slot=progress-track]]:bg-bg-subtle [&_[data-slot=progress-fill]]:rounded-none"
          />
        </span>
      ) : (
        <span className="text-small-tabular text-fg-muted">
          {done ? m.doneLabel(sizeText) : sizeText}
        </span>
      )}
      <span className="flex items-center">
        {uploading ? (
          <IconButton
            aria-label={m.cancelLabel(name)}
            onClick={() => onCancel?.(id)}
          >
            <Icon name="close" size={16} />
          </IconButton>
        ) : done ? null : (
          <>
            {failed ? (
              <IconButton
                aria-label={m.retryLabel(name)}
                onClick={() => onRetry?.(id)}
              >
                <Icon name="retry" size={16} />
              </IconButton>
            ) : null}
            <IconButton
              data-action="remove"
              aria-label={m.removeLabel(name)}
              onClick={onRemove}
            >
              <Icon name="close" size={16} />
            </IconButton>
          </>
        )}
      </span>
      {errorText !== null ? (
        <span className="col-[2/-1] flex text-small text-verdict-block">
          {errorText}
        </span>
      ) : null}
      {uploading && long && longJobNotice ? (
        <span className="col-[2/-1] text-small text-fg-muted">
          {longJobNotice}
        </span>
      ) : null}
    </li>
  );
}
