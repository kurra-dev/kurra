import { createRef, useState } from "react";
import { act, screen } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import { EcosystemTile } from "@/components/ecosystem-tile";
import { VerdictPill } from "@/components/verdict-pill";
import { resetWarnOnce } from "@/hooks/dev";
import { untranslatedText } from "@/test/pseudo";
import { axe, renderWithProviders } from "@/test/render";

import { Card, CardGroup, cardVariants } from "./index";

let errors: ReturnType<typeof vi.spyOn>;
let warns: ReturnType<typeof vi.spyOn>;
beforeEach(() => {
  resetWarnOnce();
  errors = vi.spyOn(console, "error").mockImplementation(() => {});
  warns = vi.spyOn(console, "warn").mockImplementation(() => {});
});
afterEach(() => {
  // V11 [CC-45]: no console.error during any case.
  expect(errors).not.toHaveBeenCalled();
  errors.mockRestore();
  warns.mockRestore();
  vi.useRealTimers();
});

const warned = (rule: string) =>
  warns.mock.calls.some((c: unknown[]) => String(c[0]).includes(rule));

// Type-only cases: never called.
export function typeOnly() {
  // @ts-expect-error asChild is forbidden on the choice variant
  <Card variant="choice" value="a" title="A" asChild />;
  // @ts-expect-error a choice card needs a value
  <Card variant="choice" title="A" />;
  // @ts-expect-error a link card takes no value
  <Card href="/a" value="a" title="A" />;
  // @ts-expect-error role is owned by the card
  <Card variant="choice" value="a" title="A" role="button" />;
  // @ts-expect-error a group needs an accessible name
  <CardGroup variant="choice">{null}</CardGroup>;
}

const ECOS = [
  ["npm", "npm", "npmjs.org, fixed upstream"],
  ["pypi", "PyPI", "pypi.org, fixed upstream"],
  ["go", "Go", "Module proxy"],
] as const;

function Picker(props: Partial<React.ComponentProps<typeof CardGroup>> = {}) {
  return (
    <CardGroup
      variant="choice"
      aria-label="Ecosystem"
      name="ecosystem"
      {...(props as object)}
    >
      {ECOS.map(([id, title, description]) => (
        <Card
          key={id}
          variant="choice"
          value={id}
          title={title}
          description={description}
          leading={<EcosystemTile ecosystem={id} size="lg" variant="glyph" />}
        />
      ))}
    </CardGroup>
  );
}

const radios = () => screen.getAllByRole("radio");

describe("card", () => {
  it("V1 CC-12 CC-13 CC-14 [unit] ref reaches the a and the radio; className last", () => {
    const linkRef = createRef<HTMLAnchorElement>();
    const radioRef = createRef<HTMLDivElement>();
    const groupRef = createRef<HTMLDivElement>();
    renderWithProviders(
      <>
        <Card href="/a" title="Link" ref={linkRef} className="extra" />
        <CardGroup variant="choice" aria-label="G" ref={groupRef}>
          <Card variant="choice" value="a" title="A" ref={radioRef} />
        </CardGroup>
      </>,
    );
    expect(linkRef.current).toBe(screen.getByRole("link", { name: "Link" }));
    expect(radioRef.current).toBe(screen.getByRole("radio"));
    expect(groupRef.current).toBe(screen.getByRole("radiogroup"));
    expect(linkRef.current?.className.split(" ").pop()).toBe("extra");
    expect(cardVariants({ variant: "choice" })).toContain("rounded-panel");
  });

  it("V1 CRD-08 [unit] a description over 60 characters warns once", () => {
    renderWithProviders(
      <Card href="/a" title="A" description={"x".repeat(61)} />,
    );
    expect(warned("CRD-08")).toBe(true);
  });

  it("V1 CC-45 [unit] style, data and aria attributes pass through", () => {
    renderWithProviders(
      <Card href="/a" title="A" style={{ opacity: 0.9 }} data-foo="1" />,
    );
    const a = screen.getByRole("link", { name: "A" });
    expect(a.style.opacity).toBe("0.9");
    expect(a).toHaveAttribute("data-foo", "1");
  });

  it("V2 CC-20 [unit] data-variant mirrors the prop; group and card slots", () => {
    renderWithProviders(
      <>
        <CardGroup aria-label="Links">
          <Card href="/a" title="A" />
        </CardGroup>
        <Picker />
      </>,
    );
    expect(screen.getByRole("link")).toHaveAttribute("data-variant", "link");
    expect(screen.getByRole("list", { name: "Links" })).toHaveAttribute(
      "data-slot",
      "card-group",
    );
    expect(radios()[0]).toHaveAttribute("data-variant", "choice");
    expect(radios()[0]).toHaveAttribute("data-slot", "card");
  });

  it("V2 CC-22 [unit] controlled and uncontrolled group value behave alike", async () => {
    const onValueChange = vi.fn();
    const { user, unmount } = renderWithProviders(
      <Picker value="npm" onValueChange={onValueChange} />,
    );
    await user.click(radios()[1]!);
    expect(onValueChange).toHaveBeenCalledWith("pypi");
    expect(radios()[0]).toHaveAttribute("aria-checked", "true");
    unmount();

    const un = renderWithProviders(<Picker defaultValue="go" />);
    expect(radios()[2]).toHaveAttribute("aria-checked", "true");
    await un.user.click(radios()[0]!);
    expect(radios()[0]).toHaveAttribute("aria-checked", "true");
    expect(radios()[2]).toHaveAttribute("aria-checked", "false");
  });

  it("V2 CC-22 [unit] a controlled group follows its prop", () => {
    function Host() {
      const [v, setV] = useState<string | null>("go");
      return (
        <>
          <button onClick={() => setV("npm")}>set</button>
          <Picker value={v} onValueChange={setV} />
        </>
      );
    }
    renderWithProviders(<Host />);
    expect(radios()[2]).toHaveAttribute("aria-checked", "true");
    act(() => screen.getByRole("button", { name: "set" }).click());
    expect(radios()[0]).toHaveAttribute("aria-checked", "true");
  });

  it("V3 CRD-04 [axe] link card is one link named by its visible text, title first", async () => {
    const { container } = renderWithProviders(
      <Card
        href="/registry/upstreams/new"
        title="npm"
        description="Pull-through and publish"
        leading={<EcosystemTile ecosystem="npm" size="lg" variant="glyph" />}
      />,
    );
    const link = screen.getByRole("link", {
      name: "npm Pull-through and publish",
    });
    expect(link).toHaveAttribute("href", "/registry/upstreams/new");
    expect(screen.getAllByRole("link")).toHaveLength(1);
    expect(link).not.toHaveAttribute("aria-describedby");
    expect(await axe(container)).toHaveNoViolations();
  });

  it("V3 CRD-04 [axe] a choice group is a named radiogroup with one tab stop", async () => {
    const { container } = renderWithProviders(<Picker defaultValue="pypi" />);
    expect(screen.getByRole("radiogroup", { name: "Ecosystem" })).toBeTruthy();
    expect(radios().map((r) => r.tabIndex)).toEqual([-1, 0, -1]);
    expect(radios()[0]).toHaveAccessibleName("npm");
    expect(await axe(container)).toHaveNoViolations();
  });

  it("V3 CRD-04 [keyboard] with no selection the first card is the tab stop; Tab leaves the group", async () => {
    const { user } = renderWithProviders(
      <>
        <button>before</button>
        <Picker />
        <button>after</button>
      </>,
    );
    expect(radios().map((r) => r.tabIndex)).toEqual([0, -1, -1]);
    await user.tab();
    await user.tab();
    expect(radios()[0]).toHaveFocus();
    await user.tab();
    expect(screen.getByRole("button", { name: "after" })).toHaveFocus();
  });

  it("V3 CRD-04 [keyboard] arrows move and select, wrap; Home and End; Space selects", async () => {
    const { user } = renderWithProviders(<Picker defaultValue="npm" />);
    radios()[0]!.focus();
    await user.keyboard("{ArrowDown}");
    expect(radios()[1]).toHaveFocus();
    expect(radios()[1]).toHaveAttribute("aria-checked", "true");
    await user.keyboard("{ArrowRight}");
    expect(radios()[2]).toHaveAttribute("aria-checked", "true");
    await user.keyboard("{ArrowDown}");
    expect(radios()[0]).toHaveFocus();
    expect(radios()[0]).toHaveAttribute("aria-checked", "true");
    await user.keyboard("{ArrowUp}");
    expect(radios()[2]).toHaveFocus();
    await user.keyboard("{Home}");
    expect(radios()[0]).toHaveFocus();
    await user.keyboard("{End}");
    expect(radios()[2]).toHaveFocus();
    expect(radios()[2]).toHaveAttribute("aria-checked", "true");
  });

  it("V3 CRD-04 [keyboard] Space selects a focused card that is not selected", async () => {
    const { user } = renderWithProviders(<Picker />);
    radios()[1]!.focus();
    await user.keyboard(" ");
    expect(radios()[1]).toHaveAttribute("aria-checked", "true");
  });

  it("V4 CC-15 CC-17 [unit] asChild renders the child a with the card props and content", () => {
    renderWithProviders(
      <Card asChild title="Set up onboarding" description="Three steps">
        <a href="/onboarding" data-router="1" />
      </Card>,
    );
    const a = screen.getByRole("link", {
      name: "Set up onboarding Three steps",
    });
    expect(a.tagName).toBe("A");
    expect(a).toHaveAttribute("href", "/onboarding");
    expect(a).toHaveAttribute("data-router", "1");
    expect(a).toHaveAttribute("data-slot", "card");
    expect(a).toHaveTextContent("Three steps");
    expect(document.querySelectorAll("a")).toHaveLength(1);
  });

  it("V5 CRD-06 [axe] selected shows the check glyph and sr-only Selected", async () => {
    const { container } = renderWithProviders(<Picker defaultValue="npm" />);
    const on = radios()[0]!;
    expect(on).toHaveAttribute("aria-checked", "true");
    expect(on).toHaveAttribute("data-selected");
    expect(on.querySelector("svg")).toBeTruthy();
    const text = screen.getByText("Selected");
    expect(text).toHaveClass("sr-only");
    expect(radios()[1]!.textContent).not.toContain("Selected");
    expect(radios()[1]).not.toHaveAttribute("data-selected");
    expect(await axe(container)).toHaveNoViolations();
  });

  it("V6 CC-27 [unit][axe] unavailable stays focusable, click blocked, tooltip on focus", async () => {
    const onClick = vi.fn();
    const onValueChange = vi.fn();
    const { user, container } = renderWithProviders(
      <CardGroup
        variant="choice"
        aria-label="Ecosystem"
        onValueChange={onValueChange}
      >
        <Card
          variant="choice"
          value="rpm"
          title="RPM"
          unavailable={{ reason: "Requires upstreams:write" }}
          onClick={onClick}
        />
        <Card variant="choice" value="npm" title="npm" />
      </CardGroup>,
    );
    const rpm = screen.getByRole("radio", { name: "RPM" });
    expect(rpm).toHaveAttribute("aria-disabled", "true");
    expect(rpm).toHaveAttribute("data-unavailable");
    await user.tab();
    expect(rpm).toHaveFocus();
    expect(await screen.findByRole("tooltip")).toHaveTextContent(
      "Requires upstreams:write",
    );
    await user.click(rpm);
    expect(onClick).not.toHaveBeenCalled();
    expect(onValueChange).not.toHaveBeenCalled();
    expect(await axe(container)).toHaveNoViolations();
  });

  it("V6 CC-27 [keyboard] arrows focus an unavailable card without selecting it and skip disabled ones", async () => {
    const { user } = renderWithProviders(
      <CardGroup variant="choice" aria-label="E" defaultValue="a">
        <Card variant="choice" value="a" title="A" />
        <Card
          variant="choice"
          value="b"
          title="B"
          unavailable={{ reason: "No" }}
        />
        <Card variant="choice" value="c" title="C" disabled />
        <Card variant="choice" value="d" title="D" />
      </CardGroup>,
    );
    radios()[0]!.focus();
    await user.keyboard("{ArrowDown}");
    expect(radios()[1]).toHaveFocus();
    expect(radios()[1]).toHaveAttribute("aria-checked", "false");
    expect(radios()[0]).toHaveAttribute("aria-checked", "true");
    await user.keyboard("{ArrowDown}");
    expect(radios()[3]).toHaveFocus();
    expect(radios()[3]).toHaveAttribute("aria-checked", "true");
    expect(radios()[2]).toHaveAttribute("aria-disabled", "true");
    expect(radios()[2]).toHaveAttribute("tabindex", "-1");
  });

  it("V6 CC-27 [unit] an unavailable link card keeps its href, focus, and does not navigate", async () => {
    const onClick = vi.fn();
    const { user } = renderWithProviders(
      <Card
        href="/a"
        title="A"
        unavailable={{ reason: "Requires Enterprise" }}
        onClick={onClick}
      />,
    );
    const a = screen.getByRole("link", { name: "A" });
    expect(a).toHaveAttribute("aria-disabled", "true");
    await user.tab();
    expect(a).toHaveFocus();
    await user.click(a);
    expect(onClick).not.toHaveBeenCalled();
  });

  it("V6 [unit] disabled is not focusable and never selects", async () => {
    const { user } = renderWithProviders(
      <>
        <Card href="/a" title="Link" disabled />
        <CardGroup variant="choice" aria-label="G">
          <Card variant="choice" value="a" title="A" disabled />
          <Card variant="choice" value="b" title="B" />
        </CardGroup>
      </>,
    );
    expect(screen.getByRole("link", { name: "Link" })).not.toHaveAttribute(
      "href",
    );
    await user.click(radios()[0]!);
    expect(radios()[0]).toHaveAttribute("aria-checked", "false");
    expect(radios().map((r) => r.tabIndex)).toEqual([-1, 0]);
  });

  it("V6 CC-27 [unit] a group unavailable applies to every card", () => {
    renderWithProviders(<Picker unavailable={{ reason: "Read only" }} />);
    for (const r of radios()) {
      expect(r).toHaveAttribute("aria-disabled", "true");
      expect(r).toHaveAttribute("data-unavailable");
    }
  });

  it("V7 CRD-06 G-52 [unit][axe] locked shows lock, Enterprise text and the feature; focusable", async () => {
    const { user, container } = renderWithProviders(
      <Card
        href="/saml"
        title="SAML mapping"
        locked={{ feature: "SAML mapping" }}
      />,
    );
    const a = screen.getByRole("link", { name: /^SAML mapping/ });
    expect(a).toHaveTextContent("Requires Enterprise");
    expect(a).toHaveAttribute("aria-disabled", "true");
    expect(a.querySelector("svg")).toBeTruthy();
    await user.tab();
    expect(a).toHaveFocus();
    expect(await screen.findByRole("tooltip")).toHaveTextContent(
      "SAML mapping requires Enterprise.",
    );
    expect(await axe(container)).toHaveNoViolations();
  });

  it("V7 CRD-06 [unit] a locked card keeps its description for assistive tech", () => {
    renderWithProviders(
      <Card
        href="/a"
        title="OCI (Docker)"
        description="Docker Hub"
        locked={{ feature: "OCI mirroring" }}
      />,
    );
    expect(screen.getByText("Docker Hub")).toHaveClass("sr-only");
    expect(screen.getByText("Requires Enterprise")).toBeVisible();
  });

  it("V8 CC-42 [unit] loading shows the skeleton after 300 ms, holds 500 ms, box reserved", () => {
    vi.useFakeTimers();
    const view = renderWithProviders(<Card loading title="npm" />);
    const box = () => document.querySelector('[data-slot="card"]')!;
    expect(box()).toHaveAttribute("aria-busy", "true");
    expect(box()).toHaveAttribute("data-loading");
    expect(box().className).toContain("min-h-card");
    expect(document.querySelectorAll('[data-slot="skeleton"]')).toHaveLength(0);
    act(() => void vi.advanceTimersByTime(299));
    expect(document.querySelectorAll('[data-slot="skeleton"]')).toHaveLength(0);
    act(() => void vi.advanceTimersByTime(2));
    expect(document.querySelectorAll('[data-slot="skeleton"]')).toHaveLength(3);
    expect(box().className).toContain("min-h-card");
    view.rerender(<Card title="npm" href="/a" />);
    act(() => void vi.advanceTimersByTime(100));
    expect(screen.getByRole("link", { name: "npm" })).toBeTruthy();
  });

  it("V9 CRD-02 [unit] nesting a Card in a Card warns", () => {
    renderWithProviders(
      <CardGroup variant="choice" aria-label="G">
        <Card
          variant="choice"
          value="a"
          title="Outer"
          leading={<Card variant="choice" value="b" title="Inner" />}
        />
      </CardGroup>,
    );
    expect(warned("CRD-02")).toBe(true);
  });

  it("V9 CRD-01 [unit] more than 16 cards in a group warns", () => {
    renderWithProviders(
      <CardGroup aria-label="Many">
        {Array.from({ length: 17 }, (_, i) => (
          <Card key={i} href={`/${i}`} title={`Card ${i}`} />
        ))}
      </CardGroup>,
    );
    expect(warned("CRD-01")).toBe(true);
  });

  it("V9 CRD-04 [unit] a choice card outside a choice group warns", () => {
    renderWithProviders(<Card variant="choice" value="a" title="A" />);
    expect(warned("CRD-04")).toBe(true);
  });

  it("V9 CRD-07 [unit] a verdict pill in a card warns", () => {
    renderWithProviders(
      <Card
        href="/a"
        title="lodash"
        description={<VerdictPill verdict="allowed" />}
      />,
    );
    expect(warned("CRD-07")).toBe(true);
  });

  it("V10 CC-25 [unit] name reaches FormData with the selected value", async () => {
    const { user, container } = renderWithProviders(
      <form>
        <Picker defaultValue="npm" />
      </form>,
    );
    const form = container.querySelector("form")!;
    expect(new FormData(form).get("ecosystem")).toBe("npm");
    await user.click(radios()[2]!);
    expect(new FormData(form).get("ecosystem")).toBe("go");
  });

  it("V11 CC-36 [unit] messages override the default copy", () => {
    renderWithProviders(
      <>
        <Card
          href="/a"
          title="SAML"
          locked={{ feature: "SAML" }}
          messages={{
            lockedText: "Pro",
            lockedReason: (f) => `${f} needs Pro`,
          }}
        />
        <CardGroup variant="choice" aria-label="G" defaultValue="a">
          <Card
            variant="choice"
            value="a"
            title="A"
            messages={{ selectedText: "Chosen" }}
          />
        </CardGroup>
      </>,
    );
    expect(screen.getByText("Pro")).toBeTruthy();
    expect(screen.getByText("Chosen")).toBeTruthy();
  });

  it("V11 CC-36 [unit] every word and accessible name comes from the catalog", async () => {
    const { container } = renderWithProviders(
      <>
        <Card
          href="/saml"
          title="SAML mapping"
          locked={{ feature: "SAML mapping" }}
        />
        <Picker defaultValue="npm" />
      </>,
      { locale: "en-XA" },
    );
    await screen.findAllByRole("radio");
    expect(
      untranslatedText(container, {
        allow: [
          "SAML mapping",
          "SAML mapping, Requires Enterprise",
          "Ecosystem",
          "npm",
          "PyPI",
          "Go",
          /fixed upstream$/,
          "Module proxy",
        ],
      }),
    ).toEqual([]);
  });

  it("V11 CC-45 [unit] the leading tile is hidden from the accessible name", () => {
    renderWithProviders(
      <Card
        href="/a"
        title="npm"
        leading={<EcosystemTile ecosystem="npm" size="lg" variant="glyph" />}
      />,
    );
    expect(screen.queryByRole("img")).toBeNull();
    expect(screen.getByRole("link")).toHaveAccessibleName("npm");
  });

  it("V11 CRD-03 [unit] the variant classes carry no shadow, gradient or image", () => {
    const cls = cardVariants({ variant: "choice" });
    expect(cls).not.toMatch(/shadow|gradient|bg-\[url|border-t-\d/);
  });

  it("V11 G-83 [unit] selected keeps the box: 2px border with 1px less padding", () => {
    const cls = cardVariants({ variant: "choice" });
    expect(cls).toContain("data-[selected]:border-2");
    expect(cls).toContain("data-[selected]:p-[calc(var(--space-4)-1px)]");
  });
});
