import { useEffect, useRef, useState, type ReactNode } from "react";

import { defineStates } from "@/gallery/types";

import {
  FileUpload,
  type UploadFile,
  type UploadProgress,
} from "./file-upload";

const PACKAGE_TYPES = [".tgz", ".whl", ".nupkg", ".crate", ".jar"] as const;
const LIMIT = 200_000_000;
const WIDTHS = [360, 840, 1280];
// The specimen's glyphs are a stand-in sprite for lucide (sanctioned mask).
const MASK = ["svg.lucide"];

/** A File with a chosen size, without allocating it. */
export function fakeFile(name: string, size: number): File {
  const file = new File([""], name);
  Object.defineProperty(file, "size", { value: size });
  return file;
}

const entry = (id: string, name: string, size: number): UploadFile => ({
  id,
  file: fakeFile(name, size),
});

const ROW_FILES: readonly UploadFile[] = [
  entry("a", "left-pad-1.3.0.tgz", 1_200_000),
  entry("b", "acme_utils-2.4.1-py3-none-any.whl", 3_400_000),
  entry("c", "serde-1.0.203.crate", 84_000),
];
const ROW_UPLOADS: Readonly<Record<string, UploadProgress>> = {
  b: { status: "uploading", progress: 62 },
  c: { status: "done" },
};

/** Scaffolding: picks a file through the real input, as a person would, so the refused row is real component state. */
function Picks({ files, children }: { files: File[]; children: ReactNode }) {
  const wrap = useRef<HTMLDivElement>(null);
  useEffect(() => {
    const input =
      wrap.current?.querySelector<HTMLInputElement>('input[type="file"]');
    if (!input) return;
    Object.defineProperty(input, "files", {
      value: files,
      writable: true,
      configurable: true,
    });
    input.dispatchEvent(new Event("change", { bubbles: true }));
    const timer = setTimeout(() => {
      (document.activeElement as HTMLElement | null)?.blur();
    }, 0);
    return () => clearTimeout(timer);
  }, [files]);
  return (
    <div ref={wrap} className="w-full">
      {children}
    </div>
  );
}

const OVERSIZE = [fakeFile("bigmodel-9.0.0.jar", 240_000_000)];

function Playground({ children }: { children?: ReactNode }) {
  const [files, setFiles] = useState<readonly UploadFile[]>([]);
  const [submitted, setSubmitted] = useState("");
  return (
    <form
      className="grid w-full gap-2"
      onSubmit={(event) => {
        event.preventDefault();
        const data = new FormData(event.currentTarget);
        setSubmitted(
          data
            .getAll("package")
            .map((value) => (value instanceof File ? value.name : "text"))
            .join(", "),
        );
      }}
    >
      <FileUpload
        name="package"
        accept={PACKAGE_TYPES}
        maxSize={LIMIT}
        files={files}
        onFilesChange={setFiles}
      />
      <button type="submit">Submit</button>
      <output data-testid="submitted">{submitted}</output>
      {children}
    </form>
  );
}

const LONG_NAME = "acme-internal-platform-toolkit-2.4.1-py3-none-any.whl";

export const states = defineStates([
  {
    id: "idle",
    label: "idle",
    widths: WIDTHS,
    mask: MASK,
    render: () => <FileUpload accept={PACKAGE_TYPES} maxSize={LIMIT} />,
  },
  // The four zone states below are not pixel-compared: the specimen cells omit the constraint text (and, disabled,
  // the Browse affordance), which the contract requires in every state (UPL-02, 5.2). See the handoff notes, Spec feedback.
  {
    id: "hover",
    label: "hover",
    visual: false,
    interaction: "hover",
    render: () => (
      <div data-visual-target className="w-full">
        <FileUpload accept={PACKAGE_TYPES} maxSize={LIMIT} />
      </div>
    ),
  },
  {
    id: "focus-visible",
    label: "focus-visible",
    visual: false,
    render: () => <FileUpload accept={PACKAGE_TYPES} maxSize={LIMIT} />,
  },
  {
    id: "drag-over",
    label: "drag over",
    visual: false,
    render: () => <FileUpload accept={PACKAGE_TYPES} maxSize={LIMIT} />,
  },
  {
    id: "disabled-permission",
    label: "disabled (permission)",
    visual: false,
    render: () => (
      <FileUpload
        accept={PACKAGE_TYPES}
        maxSize={LIMIT}
        unavailable={{ reason: "Requires upstreams:write" }}
      />
    ),
  },
  {
    id: "file-rows",
    label: "file rows: selected, uploading, done, error",
    widths: WIDTHS,
    mask: MASK,
    // The specimen cell shows the rows alone: the zone above them is hidden by scaffolding.
    render: () => (
      <Picks files={OVERSIZE}>
        <FileUpload
          className="[&_[data-slot=file-upload-zone]]:hidden"
          accept={PACKAGE_TYPES}
          maxSize={LIMIT}
          files={ROW_FILES}
          uploads={ROW_UPLOADS}
        />
      </Picks>
    ),
  },
  {
    id: "playground",
    label: "playground",
    visual: false,
    render: () => <Playground />,
  },
  {
    id: "compact",
    label: "compact",
    visual: false,
    render: () => (
      <FileUpload
        variant="compact"
        accept={[".lic"]}
        maxSize={1_000_000}
        messages={{ zoneLabel: "Upload kurra license file" }}
      />
    ),
  },
  {
    id: "long-name",
    label: "long name",
    visual: false,
    render: () => (
      <FileUpload
        accept={PACKAGE_TYPES}
        maxSize={LIMIT}
        files={[entry("l", LONG_NAME, 2_000_000)]}
        className="[&_[data-slot=file-upload-zone]]:hidden"
      />
    ),
  },
]);
