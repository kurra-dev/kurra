import { useEffect, useRef, useState, type ReactNode } from "react";

import { TooltipProvider, suppressTooltipFocus } from "@/components/tooltip";
import { defineStates } from "@/gallery/types";

import { preloadCodeHighlighter } from "./code-block.highlight";
import { CodeBlock } from "./index";
import type { CodeLanguage } from "./code-block.types";

const WIDTHS = [360, 840, 1280];

const NPMRC = [
  "# platform-team on kurra.acme.example",
  "registry=https://kurra.acme.example/npm/",
  "//kurra.acme.example/npm/:_authToken=<YOUR_TOKEN>",
  "always-auth=true",
].join("\n");
const PIP = [
  "[global]",
  "index-url = https://kurra.acme.example/pypi/simple/",
].join("\n");
const SETTINGS = [
  "<server>",
  "  <id>kurra</id>",
  "  <url>https://kurra.acme.example/maven/platform-team/</url>",
  "</server>",
].join("\n");
const TABS = [
  { id: "npm", label: ".npmrc", language: "ini" as const, code: NPMRC },
  { id: "pypi", label: "pip.conf", language: "ini" as const, code: PIP },
  {
    id: "maven",
    label: "settings.xml",
    language: "xml" as const,
    code: SETTINGS,
  },
];

// Scaffolding: the harness screenshots synchronously, so grammars are loaded before the state mounts.
function Ready({
  langs,
  children,
}: {
  langs: CodeLanguage[];
  children: ReactNode;
}) {
  const [done, setDone] = useState(false);
  useEffect(() => {
    let live = true;
    void Promise.all(langs.map(preloadCodeHighlighter)).then(() => {
      if (live) setDone(true);
    });
    return () => {
      live = false;
    };
  }, [langs]);
  return done ? children : null;
}

// Scaffolding: marks the element the harness drives (hover, focus) inside the real component.
function Mark({
  selector,
  children,
}: {
  selector: string;
  children: ReactNode;
}) {
  const ref = useRef<HTMLDivElement>(null);
  useEffect(() => {
    ref.current
      ?.querySelector(selector)
      ?.setAttribute("data-visual-target", "");
  });
  return (
    <div ref={ref} className="contents">
      {children}
    </div>
  );
}

// Scaffolding: real click with the clipboard stubbed and the 1.6 s timer held for the screenshot.
function Drive({ children }: { children: ReactNode }) {
  const ref = useRef<HTMLDivElement>(null);
  useEffect(() => {
    const realSetTimeout = window.setTimeout;
    const clipboard = Object.getOwnPropertyDescriptor(navigator, "clipboard");
    window.setTimeout = ((fn: TimerHandler, ms?: number, ...args: unknown[]) =>
      realSetTimeout(
        fn,
        ms === 1600 ? 3_600_000 : ms,
        ...args,
      )) as typeof window.setTimeout;
    Object.defineProperty(navigator, "clipboard", {
      configurable: true,
      value: { writeText: () => Promise.resolve() },
    });
    ref.current
      ?.querySelector<HTMLElement>("[data-slot=copy-control]")
      ?.click();
    return () => {
      window.setTimeout = realSetTimeout;
      if (clipboard) Object.defineProperty(navigator, "clipboard", clipboard);
      else delete (navigator as { clipboard?: unknown }).clipboard;
    };
  }, []);
  return (
    <div ref={ref} className="contents">
      {children}
    </div>
  );
}

const PlaceholderNote = () => (
  <p className="m-0 mt-1 text-small text-fg-muted">
    Replace{" "}
    <span className="text-syn-string underline decoration-dashed underline-offset-[3px]">
      &lt;YOUR_TOKEN&gt;
    </span>{" "}
    with the token you created. It is shown once.
  </p>
);

const WORDS = [
  "alpha",
  "bravo",
  "charlie",
  "delta",
  "echo",
  "foxtrot",
  "golf",
  "hotel",
  "india",
  "juliet",
  "kilo",
  "lima",
];
const TWELVE = WORDS.map((w) => `${w} = ${w}-value`).join("\n");
const LONG = `url=https://kurra.acme.example/maven/platform-team/releases/${"segment/".repeat(30)}end`;

export const states = defineStates([
  {
    id: "default-tabbed",
    label: "default, tabbed, line numbers",
    widths: WIDTHS,
    render: () => (
      <Ready langs={["ini", "xml"]}>
        <div className="w-full">
          <CodeBlock
            variant="tabbed"
            tabsLabel="Client configuration"
            tabs={TABS}
            lineNumbers="on"
            defaultWrap={false}
          />
          <PlaceholderNote />
        </div>
      </Ready>
    ),
  },
  {
    id: "copy-hover",
    label: "copy hover",
    interaction: "hover",
    widths: WIDTHS,
    render: () => (
      <TooltipProvider delayDuration={3_600_000}>
        <Mark selector="[data-slot=copy-control]">
          <CodeBlock
            label="bash"
            showWrapToggle={false}
            defaultWrap={false}
            code="pip install --index-url https://kurra.acme.example/pypi/simple/ lodash-py"
          />
        </Mark>
      </TooltipProvider>
    ),
  },
  {
    id: "copy-focus-visible",
    label: "copy focus-visible",
    interaction: "focus-visible",
    widths: WIDTHS,
    render: () => {
      suppressTooltipFocus(600_000);
      return (
        <Mark selector="[data-slot=copy-control]">
          <CodeBlock
            label="bash"
            showWrapToggle={false}
            defaultWrap={false}
            code="npm install lodash-es@4.17.22"
          />
        </Mark>
      );
    },
  },
  {
    id: "copied",
    label: "copied (1.6s)",
    widths: WIDTHS,
    render: () => (
      <Drive>
        <CodeBlock
          label="bash"
          showWrapToggle={false}
          defaultWrap={false}
          code="cargo add serde"
        />
      </Drive>
    ),
  },
  {
    id: "scroll-focus",
    label: "scroll region focus (long line)",
    interaction: "focus-visible",
    widths: WIDTHS,
    render: () => (
      <Mark selector="[data-slot=code-block-body]">
        <CodeBlock
          label="settings.xml"
          showWrapToggle={false}
          showCopy={false}
          defaultWrap={false}
          code="<url>https://kurra.acme.example/maven/platform-team/releases/org/apache/commons/</url>"
        />
      </Mark>
    ),
  },
  {
    id: "loading",
    label: "loading",
    widths: WIDTHS,
    render: () => <CodeBlock status="loading" label="bash" code="" />,
  },
  {
    id: "masked-token",
    label: "masked token, later view",
    widths: WIDTHS,
    render: () => (
      <CodeBlock
        label=".npmrc"
        showWrapToggle={false}
        showCopy={false}
        defaultWrap={false}
        secret
        code="//kurra.acme.example/npm/:_authToken=kur_a1b2••••••••"
      />
    ),
  },
  {
    id: "inline",
    label: "inline code",
    widths: WIDTHS,
    render: () => (
      <span>
        Set <CodeBlock variant="inline" code="registry" /> in{" "}
        <CodeBlock variant="inline" code=".npmrc" />.
      </span>
    ),
  },
  // Browser-case demos: no specimen cell, so no reference (visual: false).
  {
    id: "twelve-lines",
    label: "twelve lines, capped height",
    visual: false,
    render: () => (
      <Ready langs={["ini"]}>
        <CodeBlock label="demo.ini" language="ini" code={TWELVE} />
      </Ready>
    ),
  },
  {
    id: "wrap-on",
    label: "wrap on, long line",
    visual: false,
    render: () => <CodeBlock label="pom.xml" code={LONG} defaultWrap />,
  },
  {
    id: "no-wrap-long",
    label: "wrap off, long line",
    visual: false,
    render: () => <CodeBlock label="pom.xml" code={LONG} />,
  },
  {
    id: "tabbed-live",
    label: "tabbed, live",
    visual: false,
    render: () => (
      <Ready langs={["ini", "xml"]}>
        <CodeBlock
          variant="tabbed"
          tabsLabel="Client configuration"
          tabs={TABS}
        />
      </Ready>
    ),
  },
  {
    id: "error",
    label: "error with retry",
    visual: false,
    render: () => (
      <CodeBlock
        status="error"
        label="bash"
        code=""
        error={{ message: "Could not load the snippet", onRetry: () => {} }}
      />
    ),
  },
]);
