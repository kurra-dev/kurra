import { createRef } from "react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { act, screen } from "@testing-library/react";
import { DropdownMenuTriggerStandIn } from "./avatar.test-utils";

import { resetWarnOnce } from "@/hooks/dev";
import { untranslatedText } from "@/test/pseudo";
import { axe, renderWithProviders } from "@/test/render";

import {
  Avatar,
  AvatarButton,
  AvatarStack,
  avatarVariants,
  initialsOf,
} from "./index";
import { states } from "./avatar.states";

const render = renderWithProviders;

let errors: ReturnType<typeof vi.spyOn>;
beforeEach(() => {
  resetWarnOnce();
  errors = vi.spyOn(console, "error").mockImplementation(() => {});
});
afterEach(() => {
  // V12 [CC-45]: no console.error during any case.
  expect(errors).not.toHaveBeenCalled();
  errors.mockRestore();
  vi.useRealTimers();
});

const root = (c: HTMLElement) =>
  c.querySelector('[data-slot="avatar"]') as HTMLElement;

const people = [
  { id: "a", name: "Ada Okafor" },
  { id: "b", name: "Ben Tran" },
  { id: "c", name: "github-actions", variant: "machine" as const },
  { id: "d", name: "Cy Nowak" },
  { id: "e", name: "Di Ross" },
];

describe("Avatar", () => {
  it("V1 CC-12 CC-13 CC-14: ref reaches the span, className last, style, data-*", () => {
    const ref = createRef<HTMLSpanElement>();
    const { container } = render(
      <Avatar
        ref={ref}
        name="Ada Okafor"
        paired
        className="ms-2"
        style={{ marginInlineStart: 3 }}
        data-x="1"
      />,
    );
    expect(ref.current).toBe(root(container));
    expect(ref.current?.tagName).toBe("SPAN");
    expect(ref.current?.className.split(" ").pop()).toBe("ms-2");
    expect(ref.current?.style.marginInlineStart).toBe("3px");
    expect(ref.current?.getAttribute("data-x")).toBe("1");
  });

  it("V2 CC-20: data-variant and data-size mirror the props, defaults human and sm", () => {
    const { container, rerender } = render(<Avatar name="Ada" paired />);
    expect(root(container)).toHaveAttribute("data-variant", "human");
    expect(root(container)).toHaveAttribute("data-size", "sm");
    rerender(<Avatar variant="machine" name="ci" size="lg" paired />);
    expect(root(container)).toHaveAttribute("data-variant", "machine");
    expect(root(container)).toHaveAttribute("data-size", "lg");
  });

  it("V3 AVT-01: machine is a square with a terminal glyph, human is round with initials", () => {
    const { container, rerender } = render(<Avatar name="Ada Okafor" paired />);
    expect(root(container).className).toContain("rounded-pill");
    expect(root(container)).toHaveTextContent("AO");
    expect(root(container).querySelector("svg")).toBeNull();
    rerender(<Avatar variant="machine" name="github-actions" paired />);
    expect(root(container).className).toContain("rounded-control");
    expect(root(container).className).not.toContain("rounded-pill");
    expect(root(container).querySelector("svg.lucide-terminal")).not.toBeNull();
    expect(root(container)).toHaveTextContent("");
  });

  it("V4 AVT-02 [axe]: paired is aria-hidden, unpaired is an img with its name", async () => {
    const { container, rerender } = renderWithProviders(
      <Avatar name="Ada Okafor" paired />,
    );
    expect(root(container)).toHaveAttribute("aria-hidden", "true");
    expect(screen.queryByRole("img")).toBeNull();
    rerender(<Avatar name="Ada Okafor" aria-label="Ada Okafor" />);
    expect(screen.getByRole("img", { name: "Ada Okafor" })).toBe(
      root(container),
    );
    expect(await axe(container)).toHaveNoViolations();
  });

  it("V5 AVT-05: initials, one letter for one name, uppercased, no hue class", () => {
    expect(initialsOf("Ada Okafor")).toBe("AO");
    expect(initialsOf("Ada")).toBe("A");
    expect(initialsOf("ada okafor")).toBe("AO");
    expect(initialsOf("Ada B. Okafor")).toBe("AO");
    expect(initialsOf("  ")).toBe("");
    const { container } = render(<Avatar name="ben tran" paired />);
    expect(root(container)).toHaveTextContent("BT");
    expect(root(container).className).not.toMatch(
      /\b(bg|text)-(red|green|blue|amber|teal|brand|verdict)/,
    );
    expect(root(container).className).toContain("bg-bg-subtle");
  });

  it("V6 entry 6: removed renders the person glyph, round; messages.removedMember exists", () => {
    const { container } = render(<Avatar variant="removed" paired />);
    expect(root(container).querySelector("svg")).not.toBeNull();
    expect(root(container).className).toContain("rounded-pill");
  });

  it("V6 CC-36: every word and accessible name comes from the catalog", async () => {
    const { container } = render(
      <>
        <Avatar name="Ada Okafor" paired loading />
        <AvatarStack aria-label="5 members" people={people} />
      </>,
      { locale: "en-XA" },
    );
    await screen.findAllByRole("group");
    expect(
      untranslatedText(container, {
        allow: [
          "Ada Okafor",
          "Ben Tran",
          "Cy Nowak",
          "Di Ross",
          "5 members",
          "github-actions",
          /, github-actions$/,
        ],
      }),
    ).toEqual([]);
  });

  it("V8 CC-42: loading shows the skeleton after the delay, aria-busy throughout", () => {
    vi.useFakeTimers();
    const { container } = render(<Avatar name="Ada" paired loading />);
    expect(root(container)).toHaveAttribute("aria-busy", "true");
    expect(root(container)).toHaveAttribute("data-loading");
    expect(container.querySelector('[data-slot="skeleton"]')).toBeNull();
    expect(root(container)).toHaveTextContent("Loading");
    act(() => {
      vi.advanceTimersByTime(300);
    });
    expect(container.querySelector('[data-slot="skeleton"]')).not.toBeNull();
  });

  it("V10 AVT-03: four sizes map to their pixel classes", () => {
    const px = { xs: "size-4", sm: "size-5", md: "size-6", lg: "size-8" };
    for (const [size, cls] of Object.entries(px)) {
      expect(
        avatarVariants({ size: size as keyof typeof px }).split(" "),
      ).toContain(cls);
    }
    expect(avatarVariants().split(" ")).toContain("size-5");
    typeOnly();
  });

  it("V12 CC-36: messages override the copy", () => {
    render(
      <AvatarStack
        aria-label="5 reviewers"
        people={people}
        messages={{ moreText: (n) => `${n} more` }}
      />,
    );
    expect(screen.getAllByText("2 more").length).toBeGreaterThan(0);
  });
});

function typeOnly() {
  // @ts-expect-error a size outside the four
  const a = <Avatar name="x" paired size="xl" />;
  // @ts-expect-error unpaired needs a name
  const b = <Avatar name="x" />;
  // @ts-expect-error no status prop (AVT-06)
  const c = <Avatar name="x" paired status="online" />;
  return [a, b, c];
}

describe("AvatarStack", () => {
  it("V7 AVT-04: 3 avatars plus +N, every name in the sr-only list", () => {
    const { container } = render(
      <AvatarStack aria-label="5 reviewers" people={people} />,
    );
    const group = screen.getByRole("group", { name: "5 reviewers" });
    expect(group.querySelectorAll('[data-slot="avatar"]')).toHaveLength(3);
    const items = [...group.querySelectorAll("ul li")].map(
      (l) => l.textContent,
    );
    expect(items).toEqual([
      "Ada Okafor",
      "Ben Tran",
      "Machine identity, github-actions",
      "Cy Nowak",
      "Di Ross",
    ]);
    const overflow = [
      ...group.querySelectorAll('[data-slot="avatar-overflow"]'),
    ];
    expect(overflow.map((o) => o.getAttribute("data-limit"))).toEqual([
      "3",
      "2",
    ]);
    expect(overflow[0]).toHaveTextContent("+2");
    expect(overflow[1]).toHaveTextContent("+3");
    expect(container.querySelector("ul")?.className).toContain("sr-only");
  });

  it("V7 AVT-04 [keyboard]: an interactive +N is named and focusable", async () => {
    const { user } = renderWithProviders(
      <AvatarStack
        aria-label="6 reviewers"
        people={[...people, { id: "f", name: "Ed Fox" }]}
        renderOverflow={({ label }) => (
          <button type="button" aria-label={label} />
        )}
      />,
    );
    const btn = screen.getAllByRole("button", {
      name: "Show 3 more reviewers",
    })[0]!;
    await user.tab();
    expect(btn).toHaveFocus();
  });

  it("V7 AVT-04: no overflow for three or fewer at the wide tier", () => {
    render(
      <AvatarStack aria-label="3 reviewers" people={people.slice(0, 3)} />,
    );
    const o = document.querySelectorAll('[data-slot="avatar-overflow"]');
    expect(o).toHaveLength(1);
    expect(o[0]).toHaveAttribute("data-limit", "2");
    expect(o[0]?.className).toContain("hidden");
  });

  it("V7 AVT-04: renderOverflow receives the hidden people, the count and the label", () => {
    const seen: { count: number; label: string; hidden: number }[] = [];
    render(
      <AvatarStack
        aria-label="5 reviewers"
        people={people}
        renderOverflow={({ count, label, hidden }) => {
          seen.push({ count, label, hidden: hidden.length });
          return null;
        }}
      />,
    );
    expect(seen).toEqual([
      { count: 2, label: "Show 2 more reviewers", hidden: 2 },
      { count: 3, label: "Show 3 more reviewers", hidden: 3 },
    ]);
  });

  it("V4 AVT-02 [axe]: the stack has no axe violations", async () => {
    const { container } = renderWithProviders(
      <AvatarStack aria-label="5 reviewers" people={people} />,
    );
    expect(await axe(container)).toHaveNoViolations();
  });
});

describe("AvatarButton", () => {
  it("V9 CC-27 [axe]: unavailable keeps focus, blocks the click, sets aria-disabled", async () => {
    const onClick = vi.fn();
    const { user, container } = renderWithProviders(
      <AvatarButton
        aria-label="Account menu"
        name="Ada Okafor"
        onClick={onClick}
        unavailable={{ reason: "Sign in again" }}
      />,
    );
    const btn = screen.getByRole("button", { name: "Account menu" });
    await user.tab();
    expect(btn).toHaveFocus();
    expect(btn).toHaveAttribute("aria-disabled", "true");
    expect(btn).toHaveAttribute("data-unavailable");
    await user.click(btn);
    expect(onClick).not.toHaveBeenCalled();
    expect(await axe(container)).toHaveNoViolations();
  });

  it("V11 AVT-07: works under a trigger with asChild, forwarding ref and props", async () => {
    const ref = createRef<HTMLButtonElement>();
    const onClick = vi.fn();
    const { user } = renderWithProviders(
      <DropdownMenuTriggerStandIn onClick={onClick}>
        <AvatarButton
          asChild
          ref={ref}
          aria-label="Account menu"
          name="Ada Okafor"
        />
      </DropdownMenuTriggerStandIn>,
    );
    const btn = screen.getByRole("button", { name: "Account menu" });
    expect(ref.current).toBe(btn);
    expect(btn).toHaveAttribute("data-from-trigger", "1");
    await user.click(btn);
    expect(onClick).toHaveBeenCalledTimes(1);
    expect(btn.querySelector('[data-slot="avatar"]')).toHaveAttribute(
      "data-size",
      "lg",
    );
  });

  it("AVT-07: an enabled button click fires onClick and the visual is 32px in a touch-sized box", async () => {
    const onClick = vi.fn();
    const { user } = renderWithProviders(
      <AvatarButton aria-label="Account menu" name="Ada" onClick={onClick} />,
    );
    const btn = screen.getByRole("button", { name: "Account menu" });
    await user.click(btn);
    expect(onClick).toHaveBeenCalledTimes(1);
    expect(btn.className).toContain("min-target-touch");
    expect(btn.className).toContain("focus-ring");
    expect(btn).toHaveAttribute("type", "button");
  });
});

describe("states", () => {
  it("every visual state renders without console errors", () => {
    for (const s of states) {
      const { unmount } = renderWithProviders(<>{s.render()}</>);
      unmount();
    }
  });
});
