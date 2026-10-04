import { createRef, useState } from "react";
import { act, fireEvent, screen, waitFor } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import { Field, FieldLabel } from "@/components/field";
import { resetWarnOnce } from "@/hooks/dev";
import { untranslatedText } from "@/test/pseudo";
import { axe, renderWithProviders } from "@/test/render";

import { CodeInput } from "./index";
import { scanJson } from "./code-input.json";

let errors: ReturnType<typeof vi.spyOn>;
beforeEach(() => {
  resetWarnOnce();
  errors = vi.spyOn(console, "error").mockImplementation(() => {});
});
afterEach(() => {
  // V11 [CC-45]: no console.error during any case.
  expect(errors).not.toHaveBeenCalled();
  errors.mockRestore();
  vi.useRealTimers();
});

const root = (c: HTMLElement) =>
  c.querySelector('[data-slot="code-input"]') as HTMLElement;

// Type-only cases: never called.
export function typeOnly() {
  // @ts-expect-error maxLength is forbidden
  <CodeInput aria-label="a" maxLength={4} />;
  // @ts-expect-error rows is forbidden
  <CodeInput aria-label="a" variant="multi" rows={4} />;
  // @ts-expect-error spellCheck is fixed
  <CodeInput aria-label="a" spellCheck />;
  // @ts-expect-error syntax is single-line only
  <CodeInput aria-label="a" variant="multi" syntax="https-url" />;
  // @ts-expect-error asChild is forbidden
  <CodeInput aria-label="a" asChild />;
}

describe("code-input", () => {
  it("V1 COD-01 [unit][lint] mono class, spellcheck off, autocapitalize none, autocorrect off, ligatures-none on both variants", () => {
    for (const variant of ["single", "multi"] as const) {
      const { unmount } = renderWithProviders(
        <CodeInput aria-label="Value" variant={variant} />,
      );
      const el = screen.getByRole("textbox", { name: "Value" });
      expect(el).toHaveAttribute("spellcheck", "false");
      expect(el).toHaveAttribute("autocapitalize", "none");
      expect(el).toHaveAttribute("autocorrect", "off");
      expect(el.className).toMatch(/\btext-mono\b/);
      expect(el.className).toMatch(/\bligatures-none\b/);
      unmount();
    }
  });

  it("V1 COD-01 [unit] the multi textarea never wraps", () => {
    renderWithProviders(<CodeInput aria-label="Value" variant="multi" />);
    expect(screen.getByRole("textbox")).toHaveAttribute("wrap", "off");
    expect(screen.getByRole("textbox").className).toMatch(/whitespace-pre/);
  });

  it("V2 COD-02 [unit] no bg-bg-inset and no syn token in the class list while editable", () => {
    for (const variant of ["single", "multi"] as const) {
      const { container, unmount } = renderWithProviders(
        <CodeInput aria-label="Value" variant={variant} />,
      );
      // The field itself (root, inner box, control); Format is a Button with its own states.
      const classes = [
        root(container),
        container.querySelector('[data-slot="code-input-inner"]'),
        ...Array.from(
          container.querySelectorAll('[data-slot="code-input-inner"] *'),
        ),
      ]
        .map((e) => e?.getAttribute("class") ?? "")
        .join(" ");
      expect(classes).not.toMatch(/bg-bg-inset/);
      expect(classes).not.toMatch(/\bsyn\b|--syn|text-syn|bg-syn/);
      expect(classes).toMatch(/bg-bg-surface/);
      unmount();
    }
  });

  it("V3 COD-04 [unit] https-url accepts a plain https URL", async () => {
    const { user } = renderWithProviders(
      <CodeInput aria-label="Upstream URL" syntax="https-url" />,
    );
    const input = screen.getByRole("textbox");
    await user.type(input, "https://registry.npmjs.org");
    await user.tab();
    expect(input).not.toHaveAttribute("aria-invalid");
    expect(
      document.querySelector('[data-slot="code-input-result"]'),
    ).toBeNull();
  });

  it.each(["http://x", "https://", "registry.npmjs.org"])(
    "V3 COD-04 [unit] https-url rejects %s with invalidUrl, on blur only",
    async (bad) => {
      const { user } = renderWithProviders(
        <CodeInput aria-label="Upstream URL" syntax="https-url" />,
      );
      const input = screen.getByRole("textbox");
      await user.type(input, bad);
      expect(input).not.toHaveAttribute("aria-invalid");
      expect(screen.queryByText(/Enter a URL that starts with/)).toBeNull();
      await user.tab();
      expect(input).toHaveAttribute("aria-invalid", "true");
      expect(
        screen.getByText(
          "Enter a URL that starts with https://, for example https://registry.npmjs.org.",
        ),
      ).toBeInTheDocument();
    },
  );

  it("V3 COD-04 [unit] credentials in the URL give credentialsInUrl that does not echo the password", async () => {
    const { user, container } = renderWithProviders(
      <CodeInput aria-label="Upstream URL" syntax="https-url" />,
    );
    await user.type(
      screen.getByRole("textbox"),
      "https://user:secret@registry.npmjs.org",
    );
    await user.tab();
    const result = container.querySelector(
      '[data-slot="code-input-result"]',
    ) as HTMLElement;
    expect(result).toHaveTextContent(
      "Remove the username and password from the URL.",
    );
    expect(result.textContent).not.toContain("secret");
    expect(document.body.textContent).not.toMatch(/secret@|:secret/);
  });

  it("V3 COD-04 [unit] the error is linked by aria-describedby", async () => {
    const { user } = renderWithProviders(
      <CodeInput aria-label="Upstream URL" syntax="https-url" />,
    );
    const input = screen.getByRole("textbox");
    await user.type(input, "http://x");
    await user.tab();
    const id = input.getAttribute("aria-describedby") ?? "";
    expect(document.getElementById(id)).toHaveTextContent(
      /Enter a URL that starts with https/,
    );
  });

  it("V4 COD-05 [unit] JSON error on blur matches Line N, column M, text kept", async () => {
    const onValueChange = vi.fn();
    const { user } = renderWithProviders(
      <CodeInput
        aria-label="Policy overrides"
        variant="multi"
        defaultValue={'{\n  "a": 1\n  "b": 2\n}'}
        onValueChange={onValueChange}
      />,
    );
    const area = screen.getByRole("textbox") as HTMLTextAreaElement;
    await user.click(area);
    await user.tab();
    expect(
      screen.getByText(/^Line 3, column 3: expected a comma\.$/),
    ).toBeInTheDocument();
    expect(area.value).toBe('{\n  "a": 1\n  "b": 2\n}');
    expect(area).toHaveAttribute("aria-invalid", "true");
    expect(onValueChange).not.toHaveBeenCalled();
  });

  it("V4 COD-05 [unit] no formatting while typing, even after 5 s", async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true });
    const onValueChange = vi.fn();
    const { user } = renderWithProviders(
      <CodeInput
        aria-label="Policy overrides"
        variant="multi"
        onValueChange={onValueChange}
      />,
    );
    const area = screen.getByRole("textbox") as HTMLTextAreaElement;
    await user.click(area);
    await user.paste('{"a":1,"b":[1,2]}');
    act(() => {
      vi.advanceTimersByTime(5000);
    });
    expect(area.value).toBe('{"a":1,"b":[1,2]}');
  });

  it("V4 COD-05 [unit] Format on invalid JSON shows the position and leaves the text", async () => {
    const { user } = renderWithProviders(
      <CodeInput
        aria-label="Policy overrides"
        variant="multi"
        defaultValue={'{"a": }'}
      />,
    );
    await user.click(screen.getByRole("button", { name: "Format JSON" }));
    expect(screen.getByText(/^Line 1, column 7: /)).toBeInTheDocument();
    expect((screen.getByRole("textbox") as HTMLTextAreaElement).value).toBe(
      '{"a": }',
    );
  });

  it("V5 COD-05, COD-07 [unit][keyboard] Format indents by two spaces and keeps key order", async () => {
    const onValueChange = vi.fn();
    const { user } = renderWithProviders(
      <CodeInput
        aria-label="Policy overrides"
        variant="multi"
        defaultValue={'{"z":1,"a":{"b":[1,2],"c":{}},"10":1.50,"2":[]}'}
        onValueChange={onValueChange}
      />,
    );
    await user.tab();
    await user.tab();
    expect(screen.getByRole("button", { name: "Format JSON" })).toHaveFocus();
    await user.keyboard("{Enter}");
    expect(onValueChange).toHaveBeenCalledTimes(1);
    expect(onValueChange.mock.calls[0]?.[0]).toBe(
      '{\n  "z": 1,\n  "a": {\n    "b": [\n      1,\n      2\n    ],\n    "c": {}\n  },\n  "10": 1.50,\n  "2": []\n}',
    );
  });

  it("V5 COD-05 [unit] invalid JSON is left unchanged by Format", async () => {
    const onValueChange = vi.fn();
    const { user } = renderWithProviders(
      <CodeInput
        aria-label="Policy overrides"
        variant="multi"
        defaultValue="{oops"
        onValueChange={onValueChange}
      />,
    );
    await user.click(screen.getByRole("button", { name: "Format JSON" }));
    expect(onValueChange).not.toHaveBeenCalled();
  });

  it("V5 COD-05 [unit] a successful Format clears an earlier JSON error", async () => {
    const { user } = renderWithProviders(
      <CodeInput
        aria-label="Policy overrides"
        variant="multi"
        defaultValue={'{"a":1 "b":2}'}
      />,
    );
    const area = screen.getByRole("textbox");
    await user.click(area);
    await user.tab();
    expect(area).toHaveAttribute("aria-invalid", "true");
    fireEvent.change(area, { target: { value: '{"a":1,"b":2}' } });
    await user.click(screen.getByRole("button", { name: "Format JSON" }));
    expect(area).not.toHaveAttribute("aria-invalid", "true");
    expect(screen.queryByText(/^Line /)).toBeNull();
  });

  it("V5 COD-05 [unit] the JSON scanner names line, column and the fix", () => {
    const at = (text: string) => {
      const r = scanJson(text);
      return r.ok ? "ok" : `${r.line}:${r.column} ${r.detail}`;
    };
    expect(at("")).toBe("ok");
    expect(at("   ")).toBe("ok");
    expect(at('{"a":1,}')).toBe("1:8 trailingComma");
    expect(at("[1 2]")).toBe("1:4 comma");
    expect(at('{"a" 1}')).toBe("1:6 colon");
    expect(at("{a:1}")).toBe("1:2 key");
    expect(at('{"a":1')).toBe("1:7 endOfInput");
    expect(at('"abc')).toBe("1:1 unterminated");
    expect(at("01")).toBe("1:2 extra");
    expect(at("tru")).toBe("1:1 literal");
    expect(at("1 2")).toBe("1:3 extra");
    expect(at('"a\\x"')).toBe("1:3 escape");
    expect(at("[".repeat(150))).toContain("depth");
  });

  it("V6 COD-09 [unit] async validate success renders Reachable with a glyph", async () => {
    const validate = vi.fn(async () => ({
      tone: "success" as const,
      message: "Reachable",
    }));
    const { user, container } = renderWithProviders(
      <CodeInput
        aria-label="Upstream URL"
        syntax="https-url"
        validate={validate}
      />,
    );
    await user.type(screen.getByRole("textbox"), "https://registry.npmjs.org");
    await user.tab();
    const text = await screen.findByText("Reachable");
    expect(text).toBeInTheDocument();
    const result = container.querySelector('[data-slot="code-input-result"]')!;
    expect(result.querySelector("svg")).not.toBeNull();
    expect(validate).toHaveBeenCalledTimes(1);
  });

  it("V6 COD-09 [unit] the built-in URL check runs before the consumer's validate", async () => {
    const validate = vi.fn(() => ({ tone: "success" as const, message: "ok" }));
    const { user } = renderWithProviders(
      <CodeInput
        aria-label="Upstream URL"
        syntax="https-url"
        validate={validate}
      />,
    );
    await user.type(screen.getByRole("textbox"), "http://x");
    await user.tab();
    expect(validate).not.toHaveBeenCalled();
  });

  it("V6 COD-09 [unit] loading shows the spinner after 300 ms", () => {
    vi.useFakeTimers();
    const { container } = renderWithProviders(
      <CodeInput aria-label="Upstream URL" loading />,
    );
    expect(
      container.querySelector('[data-slot="text-input-spinner"]'),
    ).toBeNull();
    act(() => {
      vi.advanceTimersByTime(320);
    });
    expect(
      container.querySelector('[data-slot="text-input-spinner"]'),
    ).not.toBeNull();
    expect(screen.getByRole("textbox")).toHaveAttribute("aria-busy", "true");
  });

  it("V6 COD-09 [unit] a validity result is announced politely once", async () => {
    const { user } = renderWithProviders(
      <CodeInput aria-label="Upstream URL" syntax="https-url" />,
    );
    await user.type(screen.getByRole("textbox"), "http://x");
    await user.tab();
    const region = document.querySelector('[aria-live="polite"]');
    await waitFor(() =>
      expect(region?.textContent).toMatch(/Enter a URL that starts with https/),
    );
  });

  const DIGEST =
    "sha256:9f2c41d0b77a1e6c3d2f5a8b9c0e1d4f6a7b8c9d0e1f2a3b4c5d6e7f8a9b0e41a";

  it("V7 COD-03, COD-09 [unit] read-only single line has Copy by default and the full value in the input", () => {
    const { container } = renderWithProviders(
      <CodeInput aria-label="Digest" readOnly defaultValue={DIGEST} />,
    );
    const input = screen.getByRole("textbox", { name: "Digest" });
    expect(input).toHaveValue(DIGEST);
    expect(input).toHaveAttribute("readonly");
    expect(
      screen.getByRole("button", { name: "Copy digest" }),
    ).toBeInTheDocument();
    expect(input.className).not.toMatch(/whitespace-normal|break-all|wrap/);
    // The idle display is the middle-truncated twin, hidden from assistive technology.
    const twin = container.querySelector('[data-slot="code-input-shown"]');
    expect(twin).toHaveAttribute("aria-hidden", "true");
    expect(twin).toHaveValue("sha256:9f2c41…e41a");
  });

  it("V7 COD-09 [unit] copyable=false removes Copy; a short read-only value is not shortened", () => {
    const { container } = renderWithProviders(
      <CodeInput
        aria-label="Digest"
        readOnly
        copyable={false}
        defaultValue="abc"
      />,
    );
    expect(screen.queryByRole("button", { name: /Copy/ })).toBeNull();
    expect(
      container.querySelector('[data-slot="code-input-shown"]'),
    ).toBeNull();
  });

  it("V7 COD-03 [unit] an editable value is never truncated", () => {
    const { container } = renderWithProviders(
      <CodeInput aria-label="Digest" defaultValue={DIGEST} />,
    );
    expect(
      container.querySelector('[data-slot="code-input-shown"]'),
    ).toBeNull();
    expect(screen.getByRole("textbox")).toHaveValue(DIGEST);
    expect(screen.queryByRole("button", { name: /Copy/ })).toBeNull();
  });

  it("V7 COD-09 [unit] Copy writes the full value", async () => {
    const { user } = renderWithProviders(
      <CodeInput aria-label="Digest" readOnly defaultValue={DIGEST} />,
    );
    await user.click(screen.getByRole("button", { name: "Copy digest" }));
    expect(await navigator.clipboard.readText()).toBe(DIGEST);
  });

  it("V8 COD-07 [keyboard] Tab moves focus in single and multi, Escape does nothing", async () => {
    for (const variant of ["single", "multi"] as const) {
      const onValueChange = vi.fn();
      const { user, unmount } = renderWithProviders(
        <>
          <button type="button">before</button>
          <CodeInput
            aria-label="Value"
            variant={variant}
            defaultValue="abc"
            onValueChange={onValueChange}
          />
          <button type="button">after</button>
        </>,
      );
      await user.click(screen.getByRole("textbox"));
      await user.keyboard("{Escape}");
      expect(screen.getByRole("textbox")).toHaveFocus();
      await user.tab();
      expect(document.activeElement).not.toBe(screen.getByRole("textbox"));
      await user.tab({ shift: true });
      await user.tab({ shift: true });
      expect(screen.getByRole("button", { name: "before" })).toHaveFocus();
      expect(onValueChange).not.toHaveBeenCalled();
      expect((screen.getByRole("textbox") as HTMLInputElement).value).toBe(
        "abc",
      );
      unmount();
    }
  });

  it("V8 COD-07 [keyboard] Enter submits a single-line field and adds a newline in multi", async () => {
    const onSubmit = vi.fn((e: { preventDefault: () => void }) =>
      e.preventDefault(),
    );
    const { user, unmount } = renderWithProviders(
      <form onSubmit={onSubmit}>
        <CodeInput aria-label="Value" />
      </form>,
    );
    await user.type(screen.getByRole("textbox"), "abc{Enter}");
    expect(onSubmit).toHaveBeenCalledTimes(1);
    unmount();
    const multi = renderWithProviders(
      <form onSubmit={onSubmit}>
        <CodeInput aria-label="Value" variant="multi" />
      </form>,
    );
    await multi.user.type(screen.getByRole("textbox"), "a{Enter}b");
    expect((screen.getByRole("textbox") as HTMLTextAreaElement).value).toBe(
      "a\nb",
    );
    expect(onSubmit).toHaveBeenCalledTimes(1);
  });

  it("V9 COD-06 [unit] single-line paste is trimmed and newlines dropped", async () => {
    const { user } = renderWithProviders(<CodeInput aria-label="URL" />);
    const input = screen.getByRole("textbox") as HTMLInputElement;
    await user.click(input);
    await user.paste("  https://a.b\n");
    expect(input.value).toBe("https://a.b");
  });

  it("V9 COD-06 [unit] single-line paste replaces the selection and moves the caret", async () => {
    const { user } = renderWithProviders(
      <CodeInput aria-label="URL" defaultValue="https://old.host/x" />,
    );
    const input = screen.getByRole("textbox") as HTMLInputElement;
    await user.click(input);
    input.setSelectionRange(8, 16);
    await user.paste("\t new.host \n");
    expect(input.value).toBe("https://new.host/x");
    expect(input.selectionStart).toBe(8 + "new.host".length);
  });

  it("V9 COD-06 [unit] multi-line paste keeps tabs and spaces", async () => {
    const { user } = renderWithProviders(
      <CodeInput aria-label="JSON" variant="multi" />,
    );
    const area = screen.getByRole("textbox") as HTMLTextAreaElement;
    await user.click(area);
    await user.paste('\t{\n  "a": 1\n}\n');
    expect(area.value).toBe('\t{\n  "a": 1\n}\n');
  });

  it("V9 COD-06 [unit] a consumer that prevents default skips the normalization", async () => {
    const { user } = renderWithProviders(
      <CodeInput aria-label="URL" onPaste={(e) => e.preventDefault()} />,
    );
    const input = screen.getByRole("textbox") as HTMLInputElement;
    await user.click(input);
    await user.paste("  abc ");
    expect(input.value).toBe("");
  });

  it("V10 COD-08 [unit] multi rejects an insertion past 200 lines, keeps the text and shows tooLarge and the action", () => {
    const existing = Array.from({ length: 199 }, (_, i) => `l${i}`).join("\n");
    renderWithProviders(
      <CodeInput
        aria-label="JSON"
        variant="multi"
        defaultValue={existing}
        tooLargeAction={<a href="#upload">Upload a file</a>}
      />,
    );
    const area = screen.getByRole("textbox") as HTMLTextAreaElement;
    fireEvent.change(area, { target: { value: `${existing}\nx\ny` } });
    expect(area.value).toBe(existing);
    expect(
      screen.getByText("Too large for this field. Shorten the value."),
    ).toBeInTheDocument();
    expect(
      screen.getByRole("link", { name: "Upload a file" }),
    ).toBeInTheDocument();
    fireEvent.change(area, { target: { value: `${existing}\nx` } });
    expect(area.value).toBe(`${existing}\nx`);
    expect(screen.queryByText(/^Too large for this field/)).toBeNull();
  });

  it("V10 COD-08 [unit] multi rejects an insertion past 100 KB", () => {
    renderWithProviders(
      <CodeInput aria-label="JSON" variant="multi" defaultValue="a" />,
    );
    const area = screen.getByRole("textbox") as HTMLTextAreaElement;
    fireEvent.change(area, { target: { value: "x".repeat(100 * 1024 + 1) } });
    expect(area.value).toBe("a");
    expect(
      screen.getByText("Too large for this field. Shorten the value."),
    ).toBeInTheDocument();
    fireEvent.change(area, { target: { value: "x".repeat(100 * 1024) } });
    expect(area.value).toHaveLength(100 * 1024);
  });

  it("V10 COD-08 [unit] a deletion is always accepted", () => {
    const big = Array.from({ length: 205 }, () => "x").join("\n");
    renderWithProviders(
      <CodeInput aria-label="JSON" variant="multi" defaultValue={big} />,
    );
    const area = screen.getByRole("textbox") as HTMLTextAreaElement;
    fireEvent.change(area, { target: { value: big.slice(0, -2) } });
    expect(area.value).toBe(big.slice(0, -2));
  });

  it("V11 CC-12 [unit] ref reaches the input in single and the textarea in multi", () => {
    const single = createRef<HTMLInputElement>();
    const multi = createRef<HTMLTextAreaElement>();
    renderWithProviders(
      <>
        <CodeInput aria-label="One" ref={single} />
        <CodeInput aria-label="Two" variant="multi" ref={multi} />
      </>,
    );
    expect(single.current).toBe(screen.getByRole("textbox", { name: "One" }));
    expect(single.current?.tagName).toBe("INPUT");
    expect(multi.current).toBe(screen.getByRole("textbox", { name: "Two" }));
    expect(multi.current?.tagName).toBe("TEXTAREA");
  });

  it("V11 R-09 CC-13 [unit] className and style go on the root, inputClassName on the control, data-variant mirrors", () => {
    const { container } = renderWithProviders(
      <CodeInput
        aria-label="One"
        className="extra-root"
        inputClassName="extra-input"
        style={{ marginTop: 3 }}
      />,
    );
    const el = root(container);
    expect(el.className.split(" ").pop()).toBe("extra-root");
    expect(el.style.marginTop).toBe("3px");
    expect(el).toHaveAttribute("data-variant", "single");
    expect(screen.getByRole("textbox").className).toMatch(/extra-input/);
    expect(el.getAttribute("data-slot")).toBe("code-input");
    expect(
      container.querySelector('[data-slot="code-input-inner"]'),
    ).not.toBeNull();
  });

  it("V11 R-09 [unit] multi mirrors data-variant and reaches the textarea with inputClassName", () => {
    const { container } = renderWithProviders(
      <CodeInput
        aria-label="Two"
        variant="multi"
        inputClassName="extra-input"
      />,
    );
    expect(root(container)).toHaveAttribute("data-variant", "multi");
    expect(screen.getByRole("textbox").className).toMatch(/extra-input/);
  });

  it("V11 CC-22 [unit] controlled and uncontrolled parity", async () => {
    const seen: string[] = [];
    function Controlled() {
      const [v, setV] = useState("");
      return (
        <CodeInput
          aria-label="Controlled"
          value={v}
          onValueChange={(next) => {
            seen.push(next);
            setV(next);
          }}
        />
      );
    }
    const { user } = renderWithProviders(
      <>
        <Controlled />
        <CodeInput
          aria-label="Uncontrolled"
          defaultValue=""
          onValueChange={(next) => seen.push(`u:${next}`)}
        />
      </>,
    );
    await user.type(screen.getByRole("textbox", { name: "Controlled" }), "ab");
    await user.type(
      screen.getByRole("textbox", { name: "Uncontrolled" }),
      "ab",
    );
    expect(seen).toEqual(["a", "ab", "u:a", "u:ab"]);
    expect(screen.getByRole("textbox", { name: "Controlled" })).toHaveValue(
      "ab",
    );
    expect(screen.getByRole("textbox", { name: "Uncontrolled" })).toHaveValue(
      "ab",
    );
  });

  it("V11 CC-25 [unit] name is submitted with the form, for both variants", () => {
    const { container } = renderWithProviders(
      <form>
        <CodeInput aria-label="One" name="url" defaultValue="https://a.b" />
        <CodeInput
          aria-label="Two"
          name="json"
          variant="multi"
          defaultValue="{}"
        />
      </form>,
    );
    const data = new FormData(container.querySelector("form")!);
    expect(data.get("url")).toBe("https://a.b");
    expect(data.get("json")).toBe("{}");
  });

  it("V11 CC-27 [unit] unavailable locks the control and names the reason", () => {
    renderWithProviders(
      <CodeInput
        aria-label="One"
        defaultValue="x"
        unavailable={{ reason: "Only Organization admins can edit this" }}
      />,
    );
    const input = screen.getByRole("textbox");
    expect(input).toHaveAttribute("readonly");
    expect(input).toHaveAttribute("aria-disabled", "true");
    expect(input).toHaveAttribute("data-unavailable");
  });

  it("V11 CC-36 [unit] messages override the copy", async () => {
    const { user } = renderWithProviders(
      <>
        <CodeInput
          aria-label="One"
          syntax="https-url"
          messages={{ invalidUrl: "Nope" }}
        />
        <CodeInput
          aria-label="Two"
          variant="multi"
          defaultValue="{"
          messages={{ formatLabel: "Tidy" }}
        />
      </>,
    );
    await user.type(screen.getByRole("textbox", { name: "One" }), "x");
    await user.tab();
    expect(screen.getByText("Nope")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Tidy" })).toBeInTheDocument();
  });

  it("V11 CC-26 [unit] inside a field the label names the control and no result is drawn here", async () => {
    const onValidityChange = vi.fn();
    const { user, container } = renderWithProviders(
      <Field>
        <FieldLabel>Upstream URL</FieldLabel>
        <CodeInput syntax="https-url" onValidityChange={onValidityChange} />
      </Field>,
    );
    const input = screen.getByRole("textbox", { name: "Upstream URL" });
    await user.type(input, "http://x");
    await user.tab();
    expect(onValidityChange).toHaveBeenCalledWith(
      expect.objectContaining({ tone: "error" }),
    );
    expect(
      container.querySelector('[data-slot="code-input-result"]'),
    ).toBeNull();
  });

  it("V11 CC-45 [unit] read-only inside a field uses the field's read-only", () => {
    renderWithProviders(
      <Field readOnly>
        <FieldLabel>Digest</FieldLabel>
        <CodeInput defaultValue="abc" />
      </Field>,
    );
    expect(
      screen.getByRole("button", { name: "Copy digest" }),
    ).toBeInTheDocument();
  });

  it("V11 CC-45 [unit] jest-axe finds nothing in any state", async () => {
    const { container, user } = renderWithProviders(
      <>
        <CodeInput aria-label="One" syntax="https-url" />
        <CodeInput aria-label="Two" variant="multi" defaultValue="{" />
        <CodeInput aria-label="Three" readOnly defaultValue={DIGEST} />
        <CodeInput aria-label="Four" disabled defaultValue="x" />
      </>,
    );
    await user.type(screen.getByRole("textbox", { name: "One" }), "http://x");
    await user.tab();
    await user.click(screen.getByRole("textbox", { name: "Two" }));
    await user.tab();
    expect(await axe(container)).toHaveNoViolations();
  });

  it("every word and accessible name comes from the catalog", async () => {
    const { container, user } = renderWithProviders(
      <>
        <CodeInput aria-label="Fixture URL" syntax="https-url" />
        <CodeInput
          aria-label="Fixture JSON"
          variant="multi"
          defaultValue={'{\n  "a": 1\n  "b": 2\n}'}
        />
        <CodeInput aria-label="Fixture digest" readOnly defaultValue="abc" />
      </>,
      { locale: "en-XA" },
    );
    await screen.findAllByRole("textbox");
    await user.type(screen.getByRole("textbox", { name: "Fixture URL" }), "x");
    await user.click(screen.getByRole("textbox", { name: "Fixture JSON" }));
    await user.tab();
    expect(
      untranslatedText(container, {
        // "Copy" and "Copied" come from the copy control, which is localized with its own owner.
        allow: [
          "Fixture URL",
          "Fixture JSON",
          "Fixture digest",
          "Copy fixture digest",
          "Copy",
          "Copied",
        ],
      }),
    ).toEqual([]);
  });
});
