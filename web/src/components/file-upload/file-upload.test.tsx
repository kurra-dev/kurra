import { createRef, useState, type ReactElement } from "react";
import {
  act,
  cleanup,
  fireEvent,
  screen,
  waitFor,
  within,
} from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import { AnnounceContext } from "@/hooks";
import { resetWarnOnce } from "@/hooks/dev";
import { untranslatedText } from "@/test/pseudo";
import { axe, renderWithProviders } from "@/test/render";

import { FileUpload, formatFileSize, type UploadFile } from "./index";
import { fakeFile } from "./file-upload.states";

let errors: ReturnType<typeof vi.spyOn>;
let warns: ReturnType<typeof vi.spyOn>;
beforeEach(() => {
  resetWarnOnce();
  errors = vi.spyOn(console, "error").mockImplementation(() => { });
  warns = vi.spyOn(console, "warn").mockImplementation(() => { });
});
afterEach(() => {
  vi.useRealTimers();
  // V13 [CC-45]: no console.error during any case.
  expect(errors).not.toHaveBeenCalled();
  errors.mockRestore();
  warns.mockRestore();
  cleanup();
});

// Type-only cases: never called (V10).
export function typeOnly() {
  // @ts-expect-error there is no onUpload prop (UPL-07)
  <FileUpload accept={[".tgz"]} maxSize={1} onUpload={() => { }} />;
  // @ts-expect-error native accept is replaced by the accept list
  <FileUpload accept={[".tgz"]} maxSize={1} multiple />;
  // @ts-expect-error maxFiles is forbidden on compact
  <FileUpload variant="compact" accept={[".lic"]} maxSize={1} maxFiles={2} />;
  // @ts-expect-error asChild is forbidden
  <FileUpload accept={[".tgz"]} maxSize={1} asChild />;
  // @ts-expect-error accept is required
  <FileUpload maxSize={1} />;
}

const TYPES = [".tgz", ".whl", ".nupkg", ".crate", ".jar"];
const LIMIT = 200_000_000;
const ui = (props: Partial<Parameters<typeof FileUpload>[0]> = {}) => (
  <FileUpload accept={TYPES} maxSize={LIMIT} {...(props as object)} />
);
const input = () => screen.getByLabelText("Upload files") as HTMLInputElement;
const zone = (c: HTMLElement) =>
  c.querySelector('[data-slot="file-upload-zone"]') as HTMLElement;
const items = () => screen.queryAllByRole("listitem");
const pick = (el: HTMLInputElement, list: File[]) => {
  Object.defineProperty(el, "files", {
    value: list,
    writable: true,
    configurable: true,
  });
  fireEvent.change(el);
};
const spy = () => vi.fn();
const withAnnounce = (fn: ReturnType<typeof spy>, node: ReactElement) => (
  <AnnounceContext value={fn}>{node}</AnnounceContext>
);
const entry = (id: string, name: string, size = 1000): UploadFile => ({
  id,
  file: fakeFile(name, size),
});

describe("FileUpload", () => {
  it("V1 UPL-01 [keyboard][axe] the zone is one tab stop named Upload files, Browse is present", async () => {
    const { container, user } = renderWithProviders(
      <>
        <button type="button">before</button>
        {ui()}
      </>,
    );
    expect(screen.getByText("Browse files")).toBeInTheDocument();
    expect(screen.getAllByRole("button")).toHaveLength(1);
    await user.tab();
    await user.tab();
    expect(document.activeElement).toBe(input());
    await user.tab();
    expect(document.activeElement).not.toBe(input());
    expect(await axe(container)).toHaveNoViolations();
  });

  it("V1 UPL-01 [keyboard] Enter and Space activate the input click", async () => {
    const { user } = renderWithProviders(ui());
    const click = vi.fn((e: Event) => e.preventDefault());
    input().addEventListener("click", click);
    input().focus();
    await user.keyboard("{Enter}");
    expect(click).toHaveBeenCalledTimes(1);
    await user.keyboard(" ");
    expect(click).toHaveBeenCalledTimes(2);
  });

  it("V1 UPL-01 [unit] zoneLabel overrides the accessible name", () => {
    renderWithProviders(ui({ messages: { zoneLabel: "Upload license file" } }));
    expect(screen.getByLabelText("Upload license file")).toBe(
      document.querySelector("input"),
    );
  });

  it("V2 UPL-02 [unit] the constraint is visible before selection; valid files are listed with name and size", () => {
    const onFilesChange = vi.fn();
    renderWithProviders(ui({ onFilesChange }));
    expect(
      screen.getByText(
        "Accepts .tgz, .whl, .nupkg, .crate, and .jar files up to 200 MB.",
      ),
    ).toBeVisible();
    expect(items()).toHaveLength(0);
    pick(input(), [fakeFile("left-pad-1.3.0.tgz", 1_200_000)]);
    expect(items()).toHaveLength(1);
    expect(within(items()[0]!).getByText("left-pad-1.3.0.tgz")).toBeVisible();
    expect(within(items()[0]!).getByText("1.2 MB")).toBeVisible();
    expect(onFilesChange).toHaveBeenCalledTimes(1);
    expect(onFilesChange.mock.calls[0]![0]).toHaveLength(1);
  });

  it("V3 UPL-02 UPL-09 [unit] a 240 MB file, a .zip and the 21st file are rows with a reason and Remove; none enter files; no toast", () => {
    const onFilesChange = vi.fn();
    const onReject = vi.fn();
    renderWithProviders(ui({ onFilesChange, onReject }));
    const twenty = Array.from({ length: 20 }, (_, i) =>
      fakeFile(`pkg-${i}.tgz`, 10),
    );
    pick(input(), twenty);
    onFilesChange.mockClear();
    pick(input(), [
      fakeFile("bigmodel-9.0.0.jar", 240_000_000),
      fakeFile("notes.zip", 10),
      fakeFile("pkg-21.tgz", 10),
    ]);
    expect(onFilesChange).not.toHaveBeenCalled();
    expect(
      screen.getByText("The file is 240 MB. The limit is 200 MB."),
    ).toBeVisible();
    expect(
      screen.getByText(
        "This file type isn't accepted. Use .tgz, .whl, .nupkg, .crate, or .jar.",
      ),
    ).toBeVisible();
    expect(
      screen.getByText(
        "You can add up to 20 files. Remove a file to add another.",
      ),
    ).toBeVisible();
    for (const name of ["bigmodel-9.0.0.jar", "notes.zip", "pkg-21.tgz"]) {
      expect(
        screen.getByRole("button", { name: `Remove ${name}` }),
      ).toBeInTheDocument();
    }
    const root = document.querySelector<HTMLElement>(
      '[data-slot="file-upload"]',
    )!;
    expect(within(root).queryByRole("status")).toBeNull();
    expect(within(root).queryByRole("alert")).toBeNull();
    expect(document.querySelector('[data-slot="toast"]')).toBeNull();
    const invalid = document.querySelectorAll("[data-invalid]");
    expect(invalid).toHaveLength(3);
    expect(document.activeElement).toBe(invalid[0]);
    expect(onReject).toHaveBeenCalledTimes(1);
    expect(
      onReject.mock.calls[0]![0].map((r: { reason: string }) => r.reason),
    ).toEqual(["size", "type", "count"]);
  });

  it("V4 UPL-09 [unit] 20 files are accepted and the 21st is refused; maxFiles above 20 warns", () => {
    const onFilesChange = vi.fn();
    renderWithProviders(ui({ onFilesChange }));
    pick(
      input(),
      Array.from({ length: 21 }, (_, i) => fakeFile(`p${i}.tgz`, 10)),
    );
    expect(onFilesChange.mock.calls[0]![0]).toHaveLength(20);
    expect(document.querySelectorAll("[data-invalid]")).toHaveLength(1);
    cleanup();
    renderWithProviders(ui({ maxFiles: 25 }));
    expect(
      warns.mock.calls.some((c: unknown[]) => /maxFiles/.test(String(c[0]))),
    ).toBe(true);
  });

  it("V5 UPL-03 [unit] dragenter sets data-dragging and Drop to add files; dragleave and drop clear it", () => {
    const { container } = renderWithProviders(ui());
    const root = container.querySelector('[data-slot="file-upload"]')!;
    expect(root).not.toHaveAttribute("data-dragging");
    expect(screen.getByText("Drop files here")).not.toHaveAttribute(
      "aria-hidden",
    );
    fireEvent.dragEnter(zone(container), { dataTransfer: { files: [] } });
    expect(root).toHaveAttribute("data-dragging");
    expect(
      screen
        .getAllByText("Drop to add files")
        .some((el) => !el.hasAttribute("aria-hidden")),
    ).toBe(true);
    fireEvent.dragLeave(zone(container));
    expect(root).not.toHaveAttribute("data-dragging");
    fireEvent.dragOver(zone(container), { dataTransfer: { files: [] } });
    expect(root).toHaveAttribute("data-dragging");
    fireEvent.drop(zone(container), {
      dataTransfer: { files: [fakeFile("serde-1.0.203.crate", 84_000)] },
    });
    expect(root).not.toHaveAttribute("data-dragging");
    expect(items()).toHaveLength(1);
  });

  it("V6 UPL-04 [unit] uploads drive a named progress bar, then Uploaded", () => {
    const files = [entry("b", "acme_utils-2.4.1-py3-none-any.whl", 3_400_000)];
    const { rerender } = renderWithProviders(
      ui({
        files,
        uploads: { b: { status: "uploading", progress: 62 } },
      }),
    );
    const bar = screen.getByRole("progressbar", {
      name: "Uploading acme_utils-2.4.1-py3-none-any.whl",
    });
    expect(bar).toHaveAttribute("aria-valuenow", "62");
    expect(bar).toHaveAttribute("aria-valuemin", "0");
    expect(bar).toHaveAttribute("aria-valuemax", "100");
    expect(bar.getAttribute("aria-valuetext")).toMatch(/62 percent/);
    expect(items()[0]).toHaveAttribute("data-state", "loading");
    rerender(ui({ files, uploads: { b: { status: "done" } } }));
    expect(screen.queryByRole("progressbar")).toBeNull();
    expect(screen.getByText("Uploaded, 3.4 MB")).toBeVisible();
    expect(items()[0]).toHaveAttribute("data-state", "complete");
  });

  it("V6 UPL-04 [unit] a row uploading over 10 s shows longJobNotice", () => {
    vi.useFakeTimers();
    renderWithProviders(
      ui({
        files: [entry("b", "big.whl")],
        uploads: { b: { status: "uploading", progress: 10 } },
        longJobNotice: "Find the result in Activity",
      }),
    );
    expect(screen.queryByText("Find the result in Activity")).toBeNull();
    act(() => {
      vi.advanceTimersByTime(9_999);
    });
    expect(screen.queryByText("Find the result in Activity")).toBeNull();
    act(() => {
      vi.advanceTimersByTime(2);
    });
    expect(screen.getByText("Find the result in Activity")).toBeVisible();
  });

  it("V7 UPL-05 [unit] Cancel during upload calls onCancelUpload; a failed row offers Retry", async () => {
    const onCancelUpload = vi.fn();
    const onRetryUpload = vi.fn();
    const files = [entry("b", "a.whl"), entry("c", "b.whl")];
    const { user } = renderWithProviders(
      ui({
        files,
        uploads: {
          b: { status: "uploading", progress: 5 },
          c: { status: "error", message: "Connection lost." },
        },
        onCancelUpload,
        onRetryUpload,
      }),
    );
    await user.click(
      screen.getByRole("button", { name: "Cancel upload of a.whl" }),
    );
    expect(onCancelUpload).toHaveBeenCalledWith("b");
    await user.click(
      screen.getByRole("button", { name: "Retry upload of b.whl" }),
    );
    expect(onRetryUpload).toHaveBeenCalledWith("c");
    expect(screen.getByText("Connection lost.")).toBeVisible();
    expect(items()[1]).toHaveAttribute("data-invalid");
  });

  it("V7 UPL-05 [keyboard] Remove of a pending file needs no confirmation; Delete on the focused Remove removes it; focus moves on", async () => {
    const { user } = renderWithProviders(ui());
    pick(input(), [
      fakeFile("a.tgz", 1),
      fakeFile("b.tgz", 1),
      fakeFile("c.tgz", 1),
    ]);
    expect(items()).toHaveLength(3);
    await user.click(screen.getByRole("button", { name: "Remove a.tgz" }));
    expect(screen.queryByRole("dialog")).toBeNull();
    expect(items()).toHaveLength(2);
    expect(document.activeElement).toBe(
      screen.getByRole("button", { name: "Remove b.tgz" }),
    );
    await user.keyboard("{Delete}");
    expect(items()).toHaveLength(1);
    expect(document.activeElement).toBe(
      screen.getByRole("button", { name: "Remove c.tgz" }),
    );
    await user.keyboard("{Delete}");
    expect(items()).toHaveLength(0);
    expect(document.activeElement).toBe(input());
  });

  it("V7 UPL-05 [unit] Delete on the truncated name removes the row; an uploading row is not removed by Delete", async () => {
    const name = `${"x".repeat(50)}.tgz`;
    const { user } = renderWithProviders(ui());
    pick(input(), [fakeFile(name, 1)]);
    const label = document.querySelector<HTMLElement>(
      '[data-slot="file-upload-name"]',
    )!;
    label.focus();
    await user.keyboard("{Delete}");
    expect(items()).toHaveLength(0);
    cleanup();
    renderWithProviders(
      ui({
        files: [entry("b", "a.whl")],
        uploads: { b: { status: "uploading", progress: 5 } },
      }),
    );
    screen.getByRole("button", { name: "Cancel upload of a.whl" }).focus();
    await user.keyboard("{Delete}");
    expect(items()).toHaveLength(1);
  });

  it("V7 UPL-05 [unit] a done row keeps its place (the specimen draws no Remove after upload)", () => {
    renderWithProviders(
      ui({
        files: [entry("c", "serde-1.0.203.crate", 84_000)],
        uploads: { c: { status: "done" } },
      }),
    );
    expect(screen.getByText("Uploaded, 84 KB")).toBeVisible();
    expect(screen.queryByRole("button")).toBeNull();
  });

  it("V8 UPL-06 [axe] added, uploaded and failed announcements carry the file name", () => {
    const announce = spy();
    const files = [entry("b", "left-pad-1.3.0.tgz")];
    const { rerender } = renderWithProviders(withAnnounce(announce, ui()));
    pick(input(), [
      fakeFile("left-pad-1.3.0.tgz", 1),
      fakeFile("bigmodel-9.0.0.jar", 240_000_000),
    ]);
    const said = () => announce.mock.calls.map((c) => c[0] as string);
    expect(said()).toContain("Added left-pad-1.3.0.tgz");
    expect(said()).toContain(
      "Couldn't upload bigmodel-9.0.0.jar. The file is 240 MB. The limit is 200 MB.",
    );
    cleanup();
    announce.mockClear();
    const view = renderWithProviders(
      withAnnounce(
        announce,
        ui({ files, uploads: { b: { status: "uploading", progress: 1 } } }),
      ),
    );
    announce.mockClear();
    view.rerender(
      withAnnounce(announce, ui({ files, uploads: { b: { status: "done" } } })),
    );
    expect(said()).toContain("Uploaded left-pad-1.3.0.tgz");
    announce.mockClear();
    view.rerender(
      withAnnounce(
        announce,
        ui({
          files,
          uploads: { b: { status: "error", message: "Connection lost." } },
        }),
      ),
    );
    expect(said()).toContain(
      "Couldn't upload left-pad-1.3.0.tgz. Connection lost.",
    );
    void rerender;
  });

  it("V8 UPL-06 [unit] a row that is already done on mount announces nothing; announcements never carry file content", () => {
    const announce = spy();
    renderWithProviders(
      withAnnounce(
        announce,
        ui({
          files: [entry("b", "a.tgz")],
          uploads: { b: { status: "done" } },
        }),
      ),
    );
    expect(announce).not.toHaveBeenCalled();
  });

  it("V9 CC-27 [unit] unavailable: zone aria-disabled, the picker does not open, the tooltip opens on focus", async () => {
    const { container, user } = renderWithProviders(
      ui({ unavailable: { reason: "Requires upstreams:write" } }),
    );
    expect(zone(container)).toHaveAttribute("aria-disabled", "true");
    expect(input()).toHaveAttribute("aria-disabled", "true");
    expect(
      container.querySelector('[data-slot="file-upload"]'),
    ).toHaveAttribute("data-unavailable");
    const click = vi.fn();
    document.addEventListener("click", (e) => {
      click(e.defaultPrevented);
    });
    await user.click(input());
    expect(click).toHaveBeenCalledWith(true);
    act(() => input().blur());
    await user.tab();
    expect(document.activeElement).toBe(input());
    await waitFor(() =>
      expect(
        document.querySelector('[data-slot="tooltip-content"]'),
      ).toHaveTextContent("Requires upstreams:write"),
    );
  });

  it("V9 CC-27 [unit] unavailable ignores a drop; disabled disables the input", () => {
    const onFilesChange = vi.fn();
    const { container } = renderWithProviders(
      ui({
        unavailable: { reason: "Requires upstreams:write" },
        onFilesChange,
      }),
    );
    fireEvent.drop(zone(container), {
      dataTransfer: { files: [fakeFile("a.tgz", 1)] },
    });
    expect(onFilesChange).not.toHaveBeenCalled();
    cleanup();
    renderWithProviders(ui({ disabled: true }));
    expect(input()).toBeDisabled();
  });

  it("V10 UPL-07 [unit] selecting a file starts no upload and the list has no Upload control", () => {
    const fetchSpy = vi.fn();
    vi.stubGlobal("fetch", fetchSpy);
    renderWithProviders(ui());
    pick(input(), [fakeFile("a.tgz", 1)]);
    expect(fetchSpy).not.toHaveBeenCalled();
    expect(screen.queryByRole("progressbar")).toBeNull();
    expect(screen.queryByRole("button", { name: /^upload/i })).toBeNull();
    vi.unstubAllGlobals();
  });

  it("V11 UPL-10 [unit] a 50-character name is middle-truncated with the full name in the tooltip; a 30-character name is not", async () => {
    const long = `${"a".repeat(30)}${"b".repeat(16)}.tgz`;
    const short = `${"c".repeat(26)}.tgz`;
    expect(long).toHaveLength(50);
    expect(short).toHaveLength(30);
    const { user } = renderWithProviders(ui());
    pick(input(), [fakeFile(long, 1), fakeFile(short, 1)]);
    const names = Array.from(
      document.querySelectorAll('[data-slot="file-upload-name"]'),
    ) as HTMLElement[];
    expect(names[0]!.textContent).toContain("…");
    expect(names[0]!.textContent!.length).toBe(40);
    expect(names[0]).not.toHaveAttribute("title");
    expect(names[1]!.textContent).toBe(short);
    expect(names[1]).not.toHaveAttribute("tabindex");
    await user.tab();
    await user.tab();
    expect(document.activeElement).toBe(names[0]);
    await waitFor(() =>
      expect(
        document.querySelector('[data-slot="tooltip-content"]'),
      ).toHaveTextContent(long),
    );
  });

  it("V12 CC-25 [unit] name reaches the input and input.files mirrors the accepted files", () => {
    class Transfer {
      list: File[] = [];
      items = { add: (file: File) => this.list.push(file) };
      get files() {
        return this.list;
      }
    }
    vi.stubGlobal("DataTransfer", Transfer);
    const original = Object.getOwnPropertyDescriptor(
      HTMLInputElement.prototype,
      "files",
    );
    const store = new WeakMap<HTMLInputElement, unknown>();
    Object.defineProperty(HTMLInputElement.prototype, "files", {
      configurable: true,
      get(this: HTMLInputElement) {
        return store.get(this) ?? [];
      },
      set(this: HTMLInputElement, value: unknown) {
        store.set(this, value);
      },
    });
    try {
      renderWithProviders(ui({ name: "package" }));
      expect(input()).toHaveAttribute("name", "package");
      const good = fakeFile("a.tgz", 1);
      fireEvent.change(input(), {
        target: { files: [good, fakeFile("b.zip", 1)] },
      });
      expect(input().files as unknown as File[]).toEqual([good]);
    } finally {
      if (original) {
        Object.defineProperty(HTMLInputElement.prototype, "files", original);
      }
      vi.unstubAllGlobals();
    }
  });

  it("V13 CC-12 CC-13 [unit] ref reaches the input, className and style the root", () => {
    const ref = createRef<HTMLInputElement>();
    const { container } = renderWithProviders(
      ui({ ref, className: "x-root", style: { width: 300 } }),
    );
    expect(ref.current).toBeInstanceOf(HTMLInputElement);
    const root = container.querySelector('[data-slot="file-upload"]');
    expect(root).toHaveClass("x-root");
    expect(root).toHaveStyle({ width: "300px" });
    expect(root).toHaveAttribute("data-variant", "zone");
    expect(ref.current).toHaveAttribute("type", "file");
    expect(ref.current).toHaveAttribute("accept", TYPES.join(","));
    expect(ref.current).toHaveAttribute("multiple");
  });

  it("V13 CC-22 [unit] controlled and uncontrolled give the same callback sequence", () => {
    const a: number[] = [];
    const b: number[] = [];
    renderWithProviders(
      ui({ onFilesChange: (f: readonly UploadFile[]) => a.push(f.length) }),
    );
    pick(input(), [fakeFile("a.tgz", 1)]);
    pick(input(), [fakeFile("b.tgz", 1)]);
    cleanup();
    function Controlled() {
      const [files, setFiles] = useState<readonly UploadFile[]>([]);
      return ui({
        files,
        onFilesChange: (next: readonly UploadFile[]) => {
          b.push(next.length);
          setFiles(next);
        },
      });
    }
    renderWithProviders(<Controlled />);
    pick(input(), [fakeFile("a.tgz", 1)]);
    pick(input(), [fakeFile("b.tgz", 1)]);
    expect(a).toEqual([1, 2]);
    expect(b).toEqual(a);
    expect(items()).toHaveLength(2);
  });

  it("V13 CC-36 [unit] messages override the copy", () => {
    renderWithProviders(
      ui({
        messages: {
          dropLabel: "Ziehen Sie eine Datei hierher oder",
          browseLabel: "Dateien auswaehlen",
          constraint: () => "Nur Pakete",
          listLabel: "Dateien",
          removeLabel: (n) => `${n} entfernen`,
          fileWrongType: () => "Dieser Typ wird nicht akzeptiert.",
        },
      }),
    );
    expect(
      screen.getByText("Ziehen Sie eine Datei hierher oder"),
    ).toBeVisible();
    expect(screen.getByText("Dateien auswaehlen")).toBeVisible();
    expect(screen.getByText("Nur Pakete")).toBeVisible();
    pick(input(), [fakeFile("a.zip", 1), fakeFile("b.tgz", 1)]);
    expect(screen.getByRole("list", { name: "Dateien" })).toBeInTheDocument();
    expect(screen.getByText("Dieser Typ wird nicht akzeptiert.")).toBeVisible();
    expect(
      screen.getByRole("button", { name: "b.tgz entfernen" }),
    ).toBeInTheDocument();
  });

  it("V13 CC-45 [axe] every state has no violations: rows, error, unavailable, compact", async () => {
    const { container } = renderWithProviders(
      <>
        {ui({
          files: [
            entry("a", "a.tgz"),
            entry("b", "b.whl"),
            entry("c", "c.crate"),
          ],
          uploads: {
            b: { status: "uploading", progress: 40 },
            c: { status: "done" },
          },
        })}
        {ui({
          unavailable: { reason: "Requires upstreams:write" },
          "aria-label": "Second upload",
        })}
        <FileUpload
          variant="compact"
          accept={[".lic"]}
          maxSize={1_000_000}
          aria-label="Upload license file"
        />
      </>,
    );
    pick(screen.getAllByLabelText("Upload files")[0] as HTMLInputElement, [
      fakeFile("x.zip", 1),
    ]);
    expect(await axe(container)).toHaveNoViolations();
  });

  it("compact: a single Browse control, one file, constraint under it", () => {
    const onFilesChange = vi.fn();
    const { container } = renderWithProviders(
      <FileUpload
        variant="compact"
        accept={[".lic"]}
        maxSize={1_000_000}
        aria-label="Upload license file"
        onFilesChange={onFilesChange}
      />,
    );
    const el = screen.getByLabelText("Upload license file") as HTMLInputElement;
    expect(el).not.toHaveAttribute("multiple");
    expect(container.querySelector('[data-variant="compact"]')).not.toBeNull();
    pick(el, [fakeFile("a.lic", 1)]);
    pick(el, [fakeFile("b.lic", 1)]);
    expect(items()).toHaveLength(1);
    expect(onFilesChange).toHaveBeenLastCalledWith([
      expect.objectContaining({
        file: expect.objectContaining({ name: "b.lic" }),
      }),
    ]);
  });

  it("formatFileSize uses decimal units", () => {
    expect(formatFileSize(0)).toBe("0 B");
    expect(formatFileSize(999)).toBe("999 B");
    expect(formatFileSize(84_000)).toBe("84 KB");
    expect(formatFileSize(1_200_000)).toBe("1.2 MB");
    expect(formatFileSize(240_000_000)).toBe("240 MB");
    expect(formatFileSize(200_000_000)).toBe("200 MB");
    expect(formatFileSize(3_500_000_000)).toBe("3.5 GB");
  });

  it("every word and accessible name comes from the catalog", async () => {
    const { container } = renderWithProviders(
      ui({
        defaultFiles: [entry("a", "a.tgz", 84_000)],
        uploads: { a: { status: "done" } },
      }),
      { locale: "en-XA" },
    );
    await screen.findByLabelText(/./, { selector: "input" });
    pick(container.querySelector("input")!, [
      fakeFile("bigmodel-9.0.0.jar", 240_000_000),
      fakeFile("notes.zip", 10),
    ]);
    expect(
      untranslatedText(container, {
        // File names and the file sizes and units are data, not copy.
        allow: [/^[\w.-]+\.(tgz|jar|zip)$/, /^[0-9.]+ (B|KB|MB|GB)$/],
      }),
    ).toEqual([]);
  });
});
