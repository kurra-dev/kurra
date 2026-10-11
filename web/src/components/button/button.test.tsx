import { Component, createRef, type ReactNode } from "react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { act, cleanup, fireEvent, screen } from "@testing-library/react";

import { Icon } from "@/components/icon";
import { resetWarnOnce } from "@/hooks/dev";
import { axe, renderWithProviders } from "@/test/render";

import {
  Button,
  ButtonBase,
  buttonVariants,
  type ButtonProps,
  type ButtonVariant,
} from "./index";

let errors: ReturnType<typeof vi.spyOn>;
let warns: ReturnType<typeof vi.spyOn>;
beforeEach(() => {
  resetWarnOnce();
  errors = vi.spyOn(console, "error").mockImplementation(() => {});
  warns = vi.spyOn(console, "warn").mockImplementation(() => {});
});
afterEach(() => {
  vi.useRealTimers();
  expect(errors).not.toHaveBeenCalled(); // V17
  errors.mockRestore();
  warns.mockRestore();
});

const typeOnly = (fn: () => unknown): void => void fn;
const warned = (re: RegExp) =>
  warns.mock.calls.some((c: unknown[]) => re.test(String(c[0])));
const spinner = (el: HTMLElement) =>
  el.querySelector('[data-slot="spinner"]') as HTMLElement;
const spinnerShown = (el: HTMLElement) =>
  !spinner(el).className.split(" ").includes("invisible");
const VARIANTS: ButtonVariant[] = [
  "primary",
  "secondary",
  "ghost",
  "danger",
  "danger-solid",
];

class Boundary extends Component<
  { children: ReactNode; onCatch: (e: unknown) => void },
  { failed: boolean }
> {
  state = { failed: false };
  static getDerivedStateFromError() {
    return { failed: true };
  }
  componentDidCatch(error: unknown) {
    this.props.onCatch(error);
  }
  render() {
    return this.state.failed ? <p>caught</p> : this.props.children;
  }
}

describe("Button", () => {
  it("V1 CC-12: ref reaches the button, and the child with asChild", () => {
    const ref = createRef<HTMLButtonElement>();
    renderWithProviders(<Button ref={ref}>Add upstream</Button>);
    expect(ref.current).toBeInstanceOf(HTMLButtonElement);
    expect(ref.current).toBe(
      screen.getByRole("button", { name: "Add upstream" }),
    );

    cleanup();
    const aRef = createRef<HTMLButtonElement>();
    renderWithProviders(
      <Button asChild ref={aRef}>
        <a href="/registry/upstreams/new">Add upstream</a>
      </Button>,
    );
    expect((aRef.current as unknown as HTMLElement).tagName).toBe("A");
  });

  it("V2 CC-13 CC-14: className last, style merged", () => {
    renderWithProviders(
      <Button className="ms-2 rounded-none" style={{ marginInlineStart: 3 }}>
        Cancel
      </Button>,
    );
    const b = screen.getByRole("button", { name: "Cancel" });
    expect(b.className.split(" ").pop()).toBe("rounded-none");
    expect(b.className).not.toMatch(/\brounded-control\b/);
    expect(b.style.marginInlineStart).toBe("3px");
  });

  it("V3 CC-20: each variant sets data-variant and no data-size; default is secondary", () => {
    for (const variant of VARIANTS) {
      const { unmount } = renderWithProviders(
        <Button variant={variant} aria-haspopup="dialog">
          Revoke token
        </Button>,
      );
      const b = screen.getByRole("button", { name: "Revoke token" });
      expect(b).toHaveAttribute("data-variant", variant);
      expect(b).toHaveAttribute("data-slot", "button");
      expect(b).not.toHaveAttribute("data-size");
      unmount();
    }
    renderWithProviders(<Button>Cancel</Button>);
    expect(screen.getByRole("button")).toHaveAttribute(
      "data-variant",
      "secondary",
    );
    expect(buttonVariants({ variant: "danger-solid" })).toContain(
      "bg-danger-solid",
    );
    expect(buttonVariants()).toContain("h-control");
    expect(buttonVariants()).toContain("whitespace-nowrap");
  });

  it("V4 CC-27 BTN-05 [unit][axe]: unavailable is focusable, aria-disabled, blocks click, Enter, Space and submit, tooltip on focus", async () => {
    const onClick = vi.fn();
    const onSubmit = vi.fn((e: { preventDefault: () => void }) =>
      e.preventDefault(),
    );
    const { container, user } = renderWithProviders(
      <form onSubmit={onSubmit}>
        <Button
          type="submit"
          onClick={onClick}
          unavailable={{ reason: "Requires members:write" }}
        >
          Invite member
        </Button>
      </form>,
    );
    const b = screen.getByRole("button", { name: "Invite member" });
    expect(b).toHaveAttribute("aria-disabled", "true");
    expect(b).toHaveAttribute("data-unavailable");
    expect(b).toHaveAttribute("data-disabled");
    expect(b).not.toBeDisabled();
    expect(b.getAttribute("aria-describedby")).toBeTruthy();
    await user.tab();
    expect(b).toHaveFocus();
    expect(await screen.findByRole("tooltip")).toHaveTextContent(
      "Requires members:write",
    );
    const clicks: Event[] = [];
    b.addEventListener("click", (e) => clicks.push(e));
    await user.click(b);
    await user.keyboard("{Enter}");
    await user.keyboard(" ");
    expect(clicks.length).toBe(3);
    expect(clicks.every((e) => e.defaultPrevented)).toBe(true);
    expect(onClick).not.toHaveBeenCalled();
    expect(onSubmit).not.toHaveBeenCalled();
    expect(await axe(container)).toHaveNoViolations();
  });

  it("V5 BTN-05 [keyboard]: Tab reaches an unavailable button; a disabled one is skipped", async () => {
    const { user } = renderWithProviders(
      <div>
        <Button>First action</Button>
        <Button disabled>Off action</Button>
        <Button unavailable={{ reason: "Requires tokens:write" }}>
          Create token
        </Button>
        <Button>Last action</Button>
      </div>,
    );
    await user.tab();
    expect(screen.getByRole("button", { name: "First action" })).toHaveFocus();
    await user.tab();
    expect(screen.getByRole("button", { name: "Create token" })).toHaveFocus();
    await user.tab();
    expect(screen.getByRole("button", { name: "Last action" })).toHaveFocus();
  });

  it("V6 CC-27: disabled wins over unavailable; native disabled, no tooltip; asChild disabled gives aria-disabled and tabIndex -1", async () => {
    const onClick = vi.fn();
    const { user } = renderWithProviders(
      <Button disabled unavailable={{ reason: "Requires x" }} onClick={onClick}>
        Add upstream
      </Button>,
    );
    const b = screen.getByRole("button", { name: "Add upstream" });
    expect(b).toBeDisabled();
    expect(b).toHaveAttribute("data-disabled");
    expect(b).not.toHaveAttribute("data-unavailable");
    expect(b).not.toHaveAttribute("aria-describedby");
    await user.hover(b);
    expect(screen.queryByRole("tooltip")).toBeNull();
    await user.click(b);
    expect(onClick).not.toHaveBeenCalled();

    cleanup();
    const linkClick = vi.fn((e: { preventDefault: () => void }) =>
      e.preventDefault(),
    );
    renderWithProviders(
      <Button asChild disabled onClick={linkClick}>
        <a href="/registry/upstreams/new">Add upstream link</a>
      </Button>,
    );
    const a = screen.getByRole("link", { name: "Add upstream link" });
    expect(a).toHaveAttribute("aria-disabled", "true");
    expect(a).toHaveAttribute("tabindex", "-1");
    const ev = new MouseEvent("click", { bubbles: true, cancelable: true });
    a.dispatchEvent(ev);
    expect(ev.defaultPrevented).toBe(true);
    expect(linkClick).not.toHaveBeenCalled();
  });

  it("V7 BTN-07 CC-42 [unit]: aria-busy at once, no spinner at 299 ms, spinner at 300 ms, held to 800 ms; nothing shown under 300 ms", () => {
    vi.useFakeTimers();
    const onClick = vi.fn();
    const ui = (loading: boolean) => (
      <Button variant="primary" loading={loading} onClick={onClick}>
        Create token
      </Button>
    );
    const { rerender } = renderWithProviders(ui(false));
    const b = screen.getByRole("button", { name: "Create token" });
    expect(b).not.toHaveAttribute("aria-busy");
    rerender(ui(true));
    expect(b).toHaveAttribute("aria-busy", "true");
    expect(b).toHaveAttribute("data-loading");
    fireEvent.click(b);
    expect(onClick).not.toHaveBeenCalled();
    act(() => void vi.advanceTimersByTime(299));
    expect(spinnerShown(b)).toBe(false);
    act(() => void vi.advanceTimersByTime(1));
    expect(spinnerShown(b)).toBe(true);
    act(() => void vi.advanceTimersByTime(50));
    rerender(ui(false));
    expect(b).toHaveAttribute("aria-busy", "true");
    expect(spinnerShown(b)).toBe(true);
    act(() => void vi.advanceTimersByTime(449));
    expect(b).toHaveAttribute("aria-busy", "true");
    act(() => void vi.advanceTimersByTime(1));
    expect(b).not.toHaveAttribute("aria-busy");
    expect(spinnerShown(b)).toBe(false);

    // Ending under 300 ms shows nothing.
    rerender(ui(true));
    act(() => void vi.advanceTimersByTime(200));
    rerender(ui(false));
    expect(b).not.toHaveAttribute("aria-busy");
    act(() => void vi.advanceTimersByTime(400));
    expect(spinnerShown(b)).toBe(false);
  });

  it("V8 BTN-07 [unit]: label kept while busy, focus kept, repeat click ignored and prevented", async () => {
    const onClick = vi.fn();
    const { user } = renderWithProviders(
      <Button loading onClick={onClick} leading={<Icon name="plus" />}>
        Creating token
      </Button>,
    );
    const b = screen.getByRole("button", { name: "Creating token" });
    await user.tab();
    expect(b).toHaveFocus();
    const clicks: Event[] = [];
    b.addEventListener("click", (e) => clicks.push(e));
    await user.click(b);
    await user.keyboard("{Enter}");
    expect(onClick).not.toHaveBeenCalled();
    expect(clicks.every((e) => e.defaultPrevented)).toBe(true);
    expect(b).toHaveFocus();
    expect(b.querySelector('[data-slot="button-label"]')).toHaveTextContent(
      "Creating token",
    );
  });

  it("V9 CC-23(6): async onClick owns busy until settle; a rejection calls onError, else reaches an error boundary", async () => {
    let resolve!: () => void;
    renderWithProviders(
      <Button onClick={() => new Promise<void>((r) => (resolve = r))}>
        Save changes
      </Button>,
    );
    const b = screen.getByRole("button", { name: "Save changes" });
    fireEvent.click(b);
    expect(b).toHaveAttribute("aria-busy", "true");
    await act(async () => resolve());
    expect(b).not.toHaveAttribute("aria-busy");
    cleanup();

    const onError = vi.fn();
    renderWithProviders(
      <Button
        onClick={() => Promise.reject(new Error("nope"))}
        onError={onError}
      >
        Save changes
      </Button>,
    );
    await act(async () => void fireEvent.click(screen.getByRole("button")));
    expect(onError).toHaveBeenCalledWith(
      expect.objectContaining({ message: "nope" }),
    );
    expect(screen.getByRole("button")).not.toHaveAttribute("aria-busy");
    cleanup();

    const caught = vi.fn();
    renderWithProviders(
      <Boundary onCatch={caught}>
        <Button onClick={() => Promise.reject(new Error("boom"))}>
          Save changes
        </Button>
      </Boundary>,
    );
    await act(async () => void fireEvent.click(screen.getByRole("button")));
    expect(screen.getByText("caught")).toBeInTheDocument();
    expect(caught).toHaveBeenCalled();
    errors.mockClear(); // React logs the boundary catch
  });

  it("V10 CC-23(7): a submit button in a form with an action is busy while pending", async () => {
    let resolve!: () => void;
    const action = vi.fn(() => new Promise<void>((r) => (resolve = r)));
    renderWithProviders(
      <form action={action}>
        <Button type="submit">Add upstream</Button>
        <Button>Cancel</Button>
      </form>,
    );
    const submit = screen.getByRole("button", { name: "Add upstream" });
    await act(async () => void fireEvent.click(submit));
    expect(action).toHaveBeenCalled();
    expect(submit).toHaveAttribute("aria-busy", "true");
    expect(screen.getByRole("button", { name: "Cancel" })).not.toHaveAttribute(
      "aria-busy",
    );
    await act(async () => resolve());
  });

  it("V11 BTN-06 [unit]: never disabled from validity; type defaults to button; noValidate form submits", async () => {
    const onSubmit = vi.fn((e: { preventDefault: () => void }) =>
      e.preventDefault(),
    );
    const { user } = renderWithProviders(
      <form onSubmit={onSubmit} noValidate>
        <input aria-label="Name" required />
        <Button variant="primary" type="submit">
          Add upstream
        </Button>
        <Button>Cancel</Button>
      </form>,
    );
    const submit = screen.getByRole("button", { name: "Add upstream" });
    expect(submit).toBeEnabled();
    expect(screen.getByRole("button", { name: "Cancel" })).toHaveAttribute(
      "type",
      "button",
    );
    await user.click(submit);
    expect(onSubmit).toHaveBeenCalledOnce();
  });

  it("a button that is a link is never underlined, at rest or on hover", () => {
    renderWithProviders(
      <Button asChild variant="primary">
        <a href="/packages">Find a package</a>
      </Button>,
    );
    const a = screen.getByRole("link", { name: "Find a package" });
    expect(a.className).toContain("no-underline");
    expect(a.className).toContain("hover:no-underline");
  });

  it("V12 CC-15 CC-17: asChild on an anchor is a link, merges props, forwards ref; type errors", () => {
    const onClick = vi.fn((e: { preventDefault: () => void }) =>
      e.preventDefault(),
    );
    renderWithProviders(
      <Button asChild variant="primary" onClick={onClick} className="ms-2">
        <a href="/registry/upstreams/new" className="own">
          Add upstream
        </a>
      </Button>,
    );
    const a = screen.getByRole("link", { name: "Add upstream" });
    expect(a).toHaveAttribute("href", "/registry/upstreams/new");
    expect(a).toHaveAttribute("data-slot", "button");
    expect(a).toHaveAttribute("data-variant", "primary");
    expect(a.className).toContain("own");
    expect(a).not.toHaveAttribute("type");
    fireEvent.click(a);
    expect(onClick).toHaveBeenCalledOnce();

    typeOnly(() => (
      // @ts-expect-error loading is never with asChild
      <Button asChild loading>
        <a href="/x">x</a>
      </Button>
    ));
    typeOnly(() => (
      // @ts-expect-error leading is never with asChild
      <Button asChild leading={<Icon name="plus" />}>
        <a href="/x">x</a>
      </Button>
    ));
    typeOnly(() => (
      // @ts-expect-error type is never with asChild
      <Button asChild type="submit">
        <a href="/x">x</a>
      </Button>
    ));
    typeOnly(() => (
      // @ts-expect-error size is not a prop (density owns height)
      <Button size="lg">x</Button>
    ));
    typeOnly(() => (
      // @ts-expect-error trailing is chevron only
      <Button trailing="arrow">x</Button>
    ));
  });

  it("V13 BTN-09 [unit]: trailing chevron is aria-hidden and warns without aria-haspopup", () => {
    const { unmount } = renderWithProviders(
      <Button trailing="chevron">Export report</Button>,
    );
    const b = screen.getByRole("button", { name: "Export report" });
    const trailing = b.querySelector('[data-slot="button-trailing"]')!;
    expect(trailing).toHaveAttribute("aria-hidden", "true");
    expect(warned(/aria-haspopup/)).toBe(true);
    unmount();
    warns.mockClear();
    resetWarnOnce();
    renderWithProviders(
      <Button trailing="chevron" aria-haspopup="menu">
        Export report
      </Button>,
    );
    expect(warned(/aria-haspopup/)).toBe(false);
  });

  it("V13b BTN-07: with a leading icon the spinner sits in the leading slot and hides the icon; without, it overlays", () => {
    vi.useFakeTimers();
    const { rerender } = renderWithProviders(
      <Button leading={<Icon name="plus" />} loading={false}>
        Add upstream
      </Button>,
    );
    const b = screen.getByRole("button", { name: "Add upstream" });
    const slot = b.querySelector('[data-slot="button-leading"]')!;
    expect(slot).toHaveAttribute("aria-hidden", "true");
    expect(slot.querySelector('[data-slot="button-spinner"]')).not.toBeNull();
    expect(slot.firstElementChild).not.toHaveClass("invisible");
    rerender(
      <Button leading={<Icon name="plus" />} loading>
        Add upstream
      </Button>,
    );
    act(() => void vi.advanceTimersByTime(300));
    expect(slot.firstElementChild).toHaveClass("invisible");
    expect(spinnerShown(b)).toBe(true);

    rerender(<Button loading={false}>Create token</Button>);
    const plain = screen.getByRole("button", { name: "Create token" });
    expect(plain.querySelector('[data-slot="button-leading"]')).toBeNull();
    const overlay = plain.querySelector('[data-slot="button-spinner"]')!;
    expect(overlay.className).toContain("absolute");
    expect(overlay.className).toContain("inset-0");
    rerender(<Button loading>Create token</Button>);
    act(() => void vi.advanceTimersByTime(300));
    expect(spinnerShown(plain)).toBe(true);
    expect(plain.querySelector('[data-slot="button-label"]')).toHaveClass(
      "opacity-0",
    );
    expect(plain).toHaveAccessibleName("Create token");
  });

  it("V14 BTN-01 BTN-03 BTN-04 BTN-10 [unit]: dev warnings, once", () => {
    const cases: Array<[string, RegExp, () => ReactNode]> = [
      [
        "second primary",
        /One primary/,
        () => (
          <main>
            <Button variant="primary">Create token</Button>
            <Button variant="primary">Add upstream</Button>
          </main>
        ),
      ],
      [
        "long label",
        /verb plus an object/,
        () => <Button>Create and copy the token to the clipboard</Button>,
      ],
      ["Submit", /verb plus an object/, () => <Button>Submit</Button>],
      ["OK", /verb plus an object/, () => <Button>OK</Button>],
      [
        "secondary on canvas",
        /canvas/,
        () => (
          <div data-surface="canvas">
            <Button>Cancel</Button>
          </div>
        ),
      ],
      [
        "fourth header button",
        /at most 3 buttons/,
        () => (
          <div data-slot="page-header-actions">
            <Button>One</Button>
            <Button>Two</Button>
            <Button>Three</Button>
            <Button>Four</Button>
          </div>
        ),
      ],
      [
        "danger without haspopup",
        /aria-haspopup="dialog"/,
        () => <Button variant="danger">Revoke token</Button>,
      ],
    ];
    for (const [, re, ui] of cases) {
      resetWarnOnce();
      warns.mockClear();
      const { unmount } = renderWithProviders(<>{ui()}</>);
      expect(warned(re)).toBe(true);
      unmount();
    }
    // once per key
    cleanup();
    resetWarnOnce();
    warns.mockClear();
    const { rerender } = renderWithProviders(<Button>Submit</Button>);
    rerender(<Button>Yes</Button>);
    expect(warns.mock.calls.length).toBe(1);
    // clean labels never warn
    cleanup();
    resetWarnOnce();
    warns.mockClear();
    renderWithProviders(
      <div data-slot="page-header-actions">
        <Button variant="primary">Create token</Button>
        <Button>Cancel</Button>
        <Button variant="danger" aria-haspopup="dialog">
          Revoke token
        </Button>
      </div>,
    );
    expect(warns).not.toHaveBeenCalled();
  });

  it("V15 BTN-02 [unit]: danger-solid outside an alertdialog warns; inside does not", () => {
    renderWithProviders(<Button variant="danger-solid">Revoke token</Button>);
    expect(warned(/danger-solid/)).toBe(true);
    warns.mockClear();
    resetWarnOnce();
    cleanup();
    renderWithProviders(
      <div role="alertdialog" aria-label="Revoke token ci-token">
        <Button variant="danger-solid">Revoke token</Button>
      </div>,
    );
    expect(warned(/danger-solid/)).toBe(false);
  });

  it("V16 CC-45 [axe]: default, each variant, unavailable, busy and asChild anchor have no violations", async () => {
    vi.useRealTimers();
    const { container } = renderWithProviders(
      <div role="alertdialog" aria-label="Confirm">
        <Button>Cancel</Button>
        <Button variant="primary" leading={<Icon name="plus" />}>
          Add upstream
        </Button>
        <Button variant="ghost">Copy link</Button>
        <Button variant="danger" aria-haspopup="dialog">
          Revoke token
        </Button>
        <Button variant="danger-solid">Revoke token now</Button>
        <Button disabled>Off action</Button>
        <Button unavailable={{ reason: "Requires members:write" }}>
          Invite member
        </Button>
        <Button trailing="chevron" aria-haspopup="menu">
          Export report
        </Button>
        <Button asChild variant="primary">
          <a href="/registry/upstreams/new">Add upstream link</a>
        </Button>
      </div>,
    );
    expect(await axe(container)).toHaveNoViolations();
  });

  it("V16 CC-45 [axe]: a busy button with the spinner shown has no violations", async () => {
    const { container } = renderWithProviders(
      <Button loading leading={<Icon name="plus" />}>
        Creating token
      </Button>,
    );
    await act(async () => {
      await new Promise((r) => setTimeout(r, 350));
    });
    expect(spinnerShown(container)).toBe(true);
    expect(await axe(container)).toHaveNoViolations();
  });

  it("CC-45 data-* mirrors, native props, and ButtonBase without visual classes", () => {
    renderWithProviders(
      <ButtonBase
        data-slot="custom"
        aria-label="Raw"
        onFocus={() => {}}
        className="own"
      >
        Raw action
      </ButtonBase>,
    );
    const b = screen.getByRole("button", { name: "Raw" });
    expect(b).toHaveAttribute("data-slot", "custom");
    expect(b.className).toBe("own");
    expect(b).toHaveAttribute("type", "button");
  });

  it("BTN-08 CC-23(5): consumer onClick runs, pointer and key events pass through", () => {
    const calls: string[] = [];
    renderWithProviders(
      <Button
        onClick={() => void calls.push("click")}
        onKeyDown={() => void calls.push("key")}
        onFocus={() => void calls.push("focus")}
        onPointerDown={() => void calls.push("pointer")}
      >
        Cancel
      </Button>,
    );
    const b = screen.getByRole("button");
    fireEvent.pointerDown(b);
    fireEvent.keyDown(b, { key: "Tab" });
    fireEvent.focus(b);
    fireEvent.click(b);
    expect(calls).toEqual(["pointer", "key", "focus", "click"]);
  });
});

typeOnly(() => {
  const p: ButtonProps = { children: "x", variant: "primary" };
  return p;
});
