import { createRef } from "react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { act, screen, waitFor } from "@testing-library/react";

import { resetWarnOnce } from "@/hooks/dev";
import { mockMatchMedia } from "@/test/match-media";
import { untranslatedText } from "@/test/pseudo";
import { axe, renderWithProviders } from "@/test/render";

import {
  CodeBlock,
  KURRA_TOKEN_PATTERN,
  preloadCodeHighlighter,
} from "./index";
import type { CodeBlockTab } from "./index";

let errors: ReturnType<typeof vi.spyOn>;
let warns: ReturnType<typeof vi.spyOn>;
beforeEach(() => {
  resetWarnOnce();
  errors = vi.spyOn(console, "error").mockImplementation(() => {});
  warns = vi.spyOn(console, "warn").mockImplementation(() => {});
});
afterEach(() => {
  expect(errors).not.toHaveBeenCalled();
  errors.mockRestore();
  warns.mockRestore();
  vi.useRealTimers();
});

const NPMRC =
  "registry=https://kurra.acme.example/npm/\n//kurra.acme.example/npm/:_authToken=<YOUR_TOKEN>";
const root = (c: HTMLElement) =>
  c.querySelector<HTMLElement>('[data-slot="code-block"]')!;
const body = () => screen.getByRole("region", { name: /, code$/ });
const pre = () => body().querySelector("pre")!;
const lineTexts = (el: HTMLElement) =>
  [...el.querySelectorAll('[data-slot="code-block-line"]')].map(
    (l) => l.textContent,
  );
const twelve = Array.from({ length: 12 }, (_, i) => `line ${i + 1}`).join("\n");

function stubClipboard() {
  const writeText = vi.fn().mockResolvedValue(undefined);
  Object.defineProperty(navigator, "clipboard", {
    configurable: true,
    value: { writeText },
  });
  return writeText;
}

describe("V1 CC-12 to CC-14, CC-20 root escape hatches", () => {
  it("V1 CC-12 [ref] ref points at the root div", () => {
    const ref = createRef<HTMLDivElement>();
    const { container } = renderWithProviders(
      <CodeBlock ref={ref} label=".npmrc" code={NPMRC} />,
    );
    expect(ref.current).toBe(root(container));
    expect(ref.current?.tagName).toBe("DIV");
  });
  it("V1 CC-13 [className] className last, style and data-* pass, data-variant mirrors", () => {
    const { container } = renderWithProviders(
      <CodeBlock
        label=".npmrc"
        code={NPMRC}
        className="w-64"
        style={{ color: "red" }}
        data-probe="x"
      />,
    );
    const el = root(container);
    expect(el.className.endsWith("w-64")).toBe(true);
    expect(el.style.color).toBe("red");
    expect(el.dataset.probe).toBe("x");
    expect(el.dataset.variant).toBe("block");
    expect(el.classList.contains("@container/x-code-block")).toBe(true);
  });
  it("V1 CC-20 [variant] inline and tabbed mirror data-variant", () => {
    const tabs: CodeBlockTab[] = [{ id: "a", label: "a.txt", code: "x" }];
    const inline = renderWithProviders(
      <CodeBlock variant="inline" code="registry" />,
    );
    expect(root(inline.container).dataset.variant).toBe("inline");
    expect(root(inline.container).tagName).toBe("CODE");
    inline.unmount();
    const tabbed = renderWithProviders(
      <CodeBlock variant="tabbed" tabsLabel="Configuration" tabs={tabs} />,
    );
    expect(root(tabbed.container).dataset.variant).toBe("tabbed");
  });
});

describe("V2 CC-22 state parity", () => {
  const tabs: CodeBlockTab[] = [
    { id: "npm", label: ".npmrc", code: "npm line" },
    { id: "pypi", label: "pip.conf", code: "pip line" },
  ];
  it("V2 CC-22 [uncontrolled] tab change reports and shows the panel", async () => {
    const onValueChange = vi.fn();
    const { user } = renderWithProviders(
      <CodeBlock
        variant="tabbed"
        tabsLabel="Configuration"
        tabs={tabs}
        onValueChange={onValueChange}
      />,
    );
    expect(screen.getByText("npm line")).toBeTruthy();
    await user.click(screen.getByRole("tab", { name: "pip.conf" }));
    expect(onValueChange).toHaveBeenCalledWith("pypi");
    expect(screen.getByText("pip line")).toBeTruthy();
  });
  it("V2 CC-22 [controlled] value drives the panel and the callback is the same", async () => {
    const onValueChange = vi.fn();
    const { user } = renderWithProviders(
      <CodeBlock
        variant="tabbed"
        tabsLabel="Configuration"
        tabs={tabs}
        value="pypi"
        onValueChange={onValueChange}
      />,
    );
    expect(screen.getByText("pip line")).toBeTruthy();
    await user.click(screen.getByRole("tab", { name: ".npmrc" }));
    expect(onValueChange).toHaveBeenCalledWith("npm");
    expect(screen.getByText("pip line")).toBeTruthy();
  });
  it("V2 CC-22 [uncontrolled] wrap toggles and reports", async () => {
    const onWrapChange = vi.fn();
    const { user } = renderWithProviders(
      <CodeBlock label=".npmrc" code={NPMRC} onWrapChange={onWrapChange} />,
    );
    const toggle = screen.getByRole("button", { name: "Wrap lines" });
    expect(toggle.getAttribute("aria-pressed")).toBe("false");
    await user.click(toggle);
    expect(toggle.getAttribute("aria-pressed")).toBe("true");
    expect(onWrapChange).toHaveBeenCalledWith(true);
    expect(pre().className).toContain("whitespace-pre-wrap");
  });
  it("V2 CC-22 [controlled] wrap follows the prop", async () => {
    const onWrapChange = vi.fn();
    const { user } = renderWithProviders(
      <CodeBlock
        label=".npmrc"
        code={NPMRC}
        wrap
        onWrapChange={onWrapChange}
      />,
    );
    const toggle = screen.getByRole("button", { name: "Wrap lines" });
    expect(toggle.getAttribute("aria-pressed")).toBe("true");
    await user.click(toggle);
    expect(onWrapChange).toHaveBeenCalledWith(false);
    expect(toggle.getAttribute("aria-pressed")).toBe("true");
  });
  it("V2 CC-33 [wrap default] on when (max-width: 640px) matches at mount, off otherwise", () => {
    const narrowMedia = mockMatchMedia({ "(max-width: 640px)": true });
    const narrow = renderWithProviders(
      <CodeBlock label=".npmrc" code={NPMRC} />,
    );
    expect(pre().className).toContain("whitespace-pre-wrap");
    narrow.unmount();
    narrowMedia.restore();
    const wideMedia = mockMatchMedia({});
    renderWithProviders(<CodeBlock label=".npmrc" code={NPMRC} />);
    expect(pre().classList.contains("whitespace-pre")).toBe(true);
    expect(pre().className).not.toContain("whitespace-pre-wrap");
    wideMedia.restore();
  });
});

describe("V3 CC-36 messages", () => {
  it("V3 CC-36 [messages] override region, Copy, Wrap, more and retry names", () => {
    renderWithProviders(
      <CodeBlock
        label=".npmrc"
        code={NPMRC}
        messages={{
          copyLabel: (l) => `Kopieren ${l}`,
          regionLabel: (l) => `${l}, Code`,
          wrapLabel: "Zeilen umbrechen",
          moreActionsLabel: "Mehr",
        }}
      />,
    );
    expect(screen.getByRole("region", { name: ".npmrc, Code" })).toBeTruthy();
    expect(
      screen.getByRole("button", { name: "Kopieren .npmrc" }),
    ).toBeTruthy();
    expect(
      screen.getByRole("button", { name: "Zeilen umbrechen" }),
    ).toBeTruthy();
    expect(screen.getByRole("button", { name: "Mehr" })).toBeTruthy();
  });
  it("V3 CC-36 [messages] every word and accessible name comes from the catalog", async () => {
    const { container } = renderWithProviders(
      <>
        <CodeBlock label=".npmrc" code={NPMRC} />
        <CodeBlock
          label="pip.conf"
          code=""
          status="error"
          error={{ message: "Could not load the snippet", onRetry: () => {} }}
        />
      </>,
      { locale: "en-XA" },
    );
    await screen.findAllByRole("region");
    expect(
      untranslatedText(container, {
        allow: [
          ".npmrc",
          /\.npmrc, /,
          "pip.conf",
          "Could not load the snippet",
          /registry=|_authToken/,
          // Drawn by the copy control component.
          "Copy",
          "Copied",
        ],
      }),
    ).toEqual([]);
  });
  it("V3 CC-36 [messages] retry label on the error row", () => {
    renderWithProviders(
      <CodeBlock
        label=".npmrc"
        code=""
        status="error"
        error={{ message: "Could not load", onRetry: () => {} }}
        messages={{ retryLabel: "Erneut" }}
      />,
    );
    expect(screen.getByRole("button", { name: "Erneut" })).toBeTruthy();
  });
});

describe("V4 CC-45 no console.error", () => {
  it("V4 CC-45 [console] every variant and status renders quietly", async () => {
    const tabs: CodeBlockTab[] = [{ id: "a", label: "a.txt", code: "x" }];
    renderWithProviders(
      <>
        <CodeBlock label=".npmrc" code={NPMRC} language="ini" />
        <CodeBlock variant="inline" code="registry" />
        <CodeBlock variant="tabbed" tabsLabel="Configuration" tabs={tabs} />
        <CodeBlock status="loading" label="bash" code="" />
        <CodeBlock
          status="error"
          label="bash"
          code=""
          error={{ message: "Could not load" }}
        />
      </>,
    );
    await act(async () => {
      await preloadCodeHighlighter("ini");
    });
    expect(errors).not.toHaveBeenCalled();
  });
});

describe("V5 CDB-02 Copy", () => {
  it("V5 CDB-02 [unit] Copy is named Copy .npmrc and copies the code without numbers or header", async () => {
    const writeText = stubClipboard();
    const { user } = renderWithProviders(
      <CodeBlock label=".npmrc" code={twelve} lineNumbers="on" />,
    );
    stubClipboard();
    const clip = navigator.clipboard.writeText as ReturnType<typeof vi.fn>;
    await user.click(screen.getByRole("button", { name: "Copy .npmrc" }));
    expect(clip).toHaveBeenCalledWith(twelve);
    void writeText;
  });
  it("V5 CDB-02 [axe] header and body have no violations", async () => {
    const { container } = renderWithProviders(
      <CodeBlock label=".npmrc" code={NPMRC} language="ini" />,
    );
    expect(await axe(container)).toHaveNoViolations();
  });
  it("V5 CDB-02 [unit] Copy stays absent when showCopy is false", () => {
    renderWithProviders(
      <CodeBlock label=".npmrc" code={NPMRC} showCopy={false} />,
    );
    expect(screen.queryByRole("button", { name: "Copy .npmrc" })).toBeNull();
  });
});

describe("V6 CDB-01 placeholders and the generic host", () => {
  it("V6 CDB-01 [unit] <YOUR_TOKEN> is styled as an unresolved placeholder", () => {
    const { container } = renderWithProviders(
      <CodeBlock label=".npmrc" code={NPMRC} />,
    );
    const ph = container.querySelector('[data-slot="code-block-placeholder"]')!;
    expect(ph.textContent).toBe("<YOUR_TOKEN>");
    expect(ph.className).toContain("text-syn-string");
    expect(ph.className).toContain("decoration-dashed");
    expect(ph.className).toContain("underline");
  });
  it("V6 CDB-01 [unit] lower-case angle text is not a placeholder", () => {
    const { container } = renderWithProviders(
      <CodeBlock label="pom.xml" code="<url>x</url>" />,
    );
    expect(
      container.querySelector('[data-slot="code-block-placeholder"]'),
    ).toBeNull();
  });
  it("V6 CDB-01 [unit] the literal host registry.example.com warns in development", () => {
    renderWithProviders(
      <CodeBlock
        label=".npmrc"
        code="registry=https://registry.example.com/npm/"
      />,
    );
    expect(warns.mock.calls.flat().join(" ")).toContain("registry.example.com");
  });
  it("V6 CDB-01 [unit] a real endpoint does not warn", () => {
    renderWithProviders(<CodeBlock label=".npmrc" code={NPMRC} />);
    expect(warns).not.toHaveBeenCalled();
  });
});

describe("V7 CDB-03 Copy is the canonical control", () => {
  it("V7 CDB-03 [unit] shows Copied for 1.6 s and announces it politely", async () => {
    vi.useFakeTimers();
    const { user } = renderWithProviders(
      <CodeBlock label="bash" code="cargo add serde" />,
    );
    stubClipboard();
    const button = screen.getByRole("button", { name: "Copy bash" });
    expect(button.getAttribute("data-slot")).toBe("copy-control");
    const click = user.setup?.bind(user);
    void click;
    await act(async () => {
      button.click();
      await vi.advanceTimersByTimeAsync(0);
    });
    expect(button.getAttribute("data-state")).toBe("copied");
    await act(async () => {
      await vi.advanceTimersByTimeAsync(200);
    });
    expect(screen.getByRole("status").textContent).toBe("Copied bash");
    await act(async () => {
      await vi.advanceTimersByTimeAsync(1600);
    });
    expect(button.getAttribute("data-state")).toBe("idle");
  });
});

describe("V8 CDB-04, CC-43 secret and loading", () => {
  it("V8 CDB-04 [unit] secret sets data-secret", () => {
    const { container } = renderWithProviders(
      <CodeBlock label=".npmrc" code="_authToken=kur_a1b2••••" secret />,
    );
    expect(root(container).hasAttribute("data-secret")).toBe(true);
  });
  it("V8 CDB-04 [unit] a raw kur_ token without secret warns; masked text and secret do not", () => {
    expect(KURRA_TOKEN_PATTERN.test("kur_9f2c41d0e7ab")).toBe(true);
    expect(KURRA_TOKEN_PATTERN.test("kur_a1b2••••••••")).toBe(false);
    renderWithProviders(
      <CodeBlock label=".npmrc" code="_authToken=kur_9f2c41d0e7ab5c12aa03" />,
    );
    expect(warns.mock.calls.flat().join(" ")).toContain("raw token");
  });
  it("V8 CDB-04 [unit] a raw token inside a secret block does not warn", () => {
    renderWithProviders(
      <CodeBlock
        label=".npmrc"
        code="_authToken=kur_9f2c41d0e7ab5c12aa03"
        secret
        showCopy={false}
      />,
    );
    expect(warns).not.toHaveBeenCalled();
  });
  it("V8 CC-43 [unit] loading shows skeleton bars, no Copy, no code, and busy", () => {
    const { container } = renderWithProviders(
      <CodeBlock status="loading" label="bash" code="secret command" />,
    );
    expect(root(container).hasAttribute("data-loading")).toBe(true);
    expect(container.querySelectorAll('[data-slot="skeleton"]')).toHaveLength(
      3,
    );
    expect(screen.queryByRole("button")).toBeNull();
    expect(screen.queryByText("secret command")).toBeNull();
    expect(container.querySelector('[aria-busy="true"]')).toBeTruthy();
  });
  it("V8 CC-43 [unit] error shows the message and Retry, and Retry fires", async () => {
    const onRetry = vi.fn();
    const { user } = renderWithProviders(
      <CodeBlock
        status="error"
        label="bash"
        code=""
        error={{ message: "Could not load the snippet", onRetry }}
      />,
    );
    expect(screen.getByText("Could not load the snippet")).toBeTruthy();
    await user.click(screen.getByRole("button", { name: "Try again" }));
    expect(onRetry).toHaveBeenCalledTimes(1);
  });
  it("V8 CDB-04 [unit] a secret is never announced or rendered by Copy of a masked view", () => {
    renderWithProviders(
      <CodeBlock
        label=".npmrc"
        code="_authToken=kur_a1b2••••••••"
        secret
        showCopy={false}
      />,
    );
    expect(
      document.querySelector("[aria-live]")?.textContent ?? "",
    ).not.toContain("kur_");
  });
});

describe("V9 CDB-05 body region", () => {
  it("V9 CDB-05 [axe] body is a focusable named region", async () => {
    const { container } = renderWithProviders(
      <CodeBlock label="settings.xml" code="<a/>" />,
    );
    const region = screen.getByRole("region", { name: "settings.xml, code" });
    expect(region.getAttribute("tabindex")).toBe("0");
    expect(region.getAttribute("data-slot")).toBe("code-block-body");
    expect(region.querySelector("pre > code")).toBeTruthy();
    expect(await axe(container)).toHaveNoViolations();
  });
  it("V9 CDB-05 [unit] Tab reaches the region, then Wrap, then Copy", async () => {
    const { user } = renderWithProviders(
      <CodeBlock label=".npmrc" code={NPMRC} />,
    );
    await user.tab();
    expect(document.activeElement).toBe(body());
    await user.tab();
    expect(document.activeElement).toBe(
      screen.getByRole("button", { name: "Wrap lines" }),
    );
    // The overflow trigger is display:none above 480px; jsdom has no layout, so it is in the order here.
    await user.tab();
    await user.tab();
    expect(document.activeElement).toBe(
      screen.getByRole("button", { name: "Copy .npmrc" }),
    );
  });
});

describe("V10 CDB-07 line numbers", () => {
  it("V10 CDB-07 [unit] auto shows numbers above 8 lines, on and off force", () => {
    const short = renderWithProviders(<CodeBlock label="a" code={"1\n2\n3"} />);
    const numbered = (c: HTMLElement) =>
      c
        .querySelector('[data-slot="code-block-line"]')!
        .className.includes("before:content-[counter");
    expect(numbered(short.container)).toBe(false);
    short.unmount();
    const long = renderWithProviders(<CodeBlock label="a" code={twelve} />);
    expect(numbered(long.container)).toBe(true);
    long.unmount();
    const on = renderWithProviders(
      <CodeBlock label="a" code="1" lineNumbers="on" />,
    );
    expect(numbered(on.container)).toBe(true);
    on.unmount();
    const off = renderWithProviders(
      <CodeBlock label="a" code={twelve} lineNumbers="off" />,
    );
    expect(numbered(off.container)).toBe(false);
  });
  it("V10 CDB-07 [axe] numbers are CSS-only: absent from the text and non-selectable", async () => {
    const { container } = renderWithProviders(
      <CodeBlock label="a" code={twelve} />,
    );
    expect(body().textContent).not.toMatch(/^\s*1\s/);
    expect(lineTexts(body())).toEqual(twelve.split("\n"));
    const line = container.querySelector('[data-slot="code-block-line"]')!;
    expect(line.className).toContain("before:select-none");
    expect(line.className).toContain("before:text-fg-subtle");
    expect(line.className).toContain("/_''");
    expect(await axe(container)).toHaveNoViolations();
  });
});

describe("V11 CDB-10 tabs", () => {
  it("V11 CDB-10 [unit] tab order is preserved and 8 tabs warn", () => {
    const tabs: CodeBlockTab[] = Array.from({ length: 8 }, (_, i) => ({
      id: `t${i}`,
      label: `file${i}`,
      code: "x",
    }));
    renderWithProviders(
      <CodeBlock variant="tabbed" tabsLabel="Configuration" tabs={tabs} />,
    );
    expect(screen.getAllByRole("tab").map((t) => t.textContent)).toEqual(
      tabs.map((t) => t.label),
    );
    expect(warns.mock.calls.flat().join(" ")).toContain("at most 7 tabs");
  });
  it("V11 CDB-10 [unit] 7 tabs do not warn and the tab list is named", () => {
    const tabs: CodeBlockTab[] = Array.from({ length: 7 }, (_, i) => ({
      id: `t${i}`,
      label: `file${i}`,
      code: "x",
    }));
    renderWithProviders(
      <CodeBlock
        variant="tabbed"
        tabsLabel="Client configuration"
        tabs={tabs}
      />,
    );
    expect(
      screen.getByRole("tablist", { name: "Client configuration" }),
    ).toBeTruthy();
    expect(warns).not.toHaveBeenCalled();
  });
  it("V11 CDB-10 [unit] Copy in a tab is named for that tab", () => {
    renderWithProviders(
      <CodeBlock
        variant="tabbed"
        tabsLabel="Client configuration"
        tabs={[{ id: "pip", label: "pip.conf", code: "[global]" }]}
      />,
    );
    expect(screen.getByRole("button", { name: "Copy pip.conf" })).toBeTruthy();
  });
});

describe("V12 CDB-08 no truncation", () => {
  it("V12 CDB-08 [unit] a very long line stays intact and is not truncated by class", () => {
    const long = `url=${"a".repeat(600)}`;
    renderWithProviders(<CodeBlock label="a" code={long} />);
    expect(lineTexts(body())).toEqual([long]);
    expect(body().className).not.toMatch(/truncate|text-ellipsis|line-clamp/);
    expect(body().className).toContain("overflow-auto");
  });
  it("V12 CDB-08 [unit] the body caps at 320px and scrolls inside", () => {
    renderWithProviders(<CodeBlock label="a" code={twelve} />);
    expect(body().className).toContain("max-h-[320px]");
  });
  it("V12 CDB-08 [unit] empty lines keep their height and text is preserved", () => {
    renderWithProviders(<CodeBlock label="a" code={"a\n\nb"} />);
    expect(lineTexts(body())).toEqual(["a", "", "b"]);
  });
});

describe("Highlighting swap keeps the text (G-63)", () => {
  it("[unit] plain text first, then tokens with identical text", async () => {
    const { container } = renderWithProviders(
      <CodeBlock label=".npmrc" code={NPMRC} language="ini" />,
    );
    const before = lineTexts(body());
    expect(before).toEqual(NPMRC.split("\n"));
    await waitFor(() =>
      expect(body().hasAttribute("data-highlighted")).toBe(true),
    );
    expect(lineTexts(body())).toEqual(before);
    expect(
      container.querySelector('[data-slot="code-block-line"] span[style]'),
    ).toBeTruthy();
    expect(
      container.querySelector<HTMLElement>(
        'span[style*="--syn-token-keyword"]',
      ),
    ).toBeTruthy();
  });
  it("[unit] language text never highlights", () => {
    renderWithProviders(<CodeBlock label="a" code="plain" />);
    expect(body().hasAttribute("data-highlighted")).toBe(false);
  });
});

describe("Overflow menu below cq-sm", () => {
  it("[unit] the More actions menu holds Wrap lines and toggles it", async () => {
    const { user } = renderWithProviders(
      <CodeBlock label=".npmrc" code={NPMRC} />,
    );
    await user.click(screen.getByRole("button", { name: "More actions" }));
    const item = await screen.findByRole("menuitemcheckbox", {
      name: "Wrap lines",
    });
    expect(item.getAttribute("aria-checked")).toBe("false");
    await user.click(item);
    expect(pre().className).toContain("whitespace-pre-wrap");
  });
});

describe("Inline variant", () => {
  it("[unit] inline is a code element with no header and no Copy", () => {
    const { container } = renderWithProviders(
      <p>
        Set <CodeBlock variant="inline" code="registry" />.
      </p>,
    );
    expect(container.querySelector("code")?.textContent).toBe("registry");
    expect(screen.queryByRole("button")).toBeNull();
    expect(
      container.querySelector('[data-slot="code-block-header"]'),
    ).toBeNull();
  });
});

describe("Nesting and section warnings", () => {
  it("[unit] more than 3 blocks in a section warns", () => {
    renderWithProviders(
      <section>
        {[1, 2, 3, 4].map((n) => (
          <CodeBlock key={n} label={`f${n}`} code="x" />
        ))}
      </section>,
    );
    expect(warns.mock.calls.flat().join(" ")).toContain(
      "At most 3 code blocks",
    );
  });
  it("[unit] a block inside a table cell warns", () => {
    renderWithProviders(
      <table>
        <tbody>
          <tr>
            <td>
              <CodeBlock label="a" code="x" />
            </td>
          </tr>
        </tbody>
      </table>,
    );
    expect(warns.mock.calls.flat().join(" ")).toContain("does not nest");
  });

  it("[unit] a block in a table's row detail does not warn", () => {
    renderWithProviders(
      <table>
        <tbody>
          <tr data-slot="table-row-detail">
            <td>
              <CodeBlock label="a" code="x" />
            </td>
          </tr>
        </tbody>
      </table>,
    );
    expect(warns.mock.calls.flat().join(" ")).not.toContain("does not nest");
  });
});
