import { describe, expect, it, vi } from "vitest";
import { render, screen, fireEvent } from "@testing-library/react";

import { EffectiveSettingsForm } from "@/components/effective-settings-form";

describe("EffectiveSettingsForm", () => {
  it("infers one control per key from the current value's type", () => {
    render(
      <EffectiveSettingsForm
        settings={{ npm_upstream_url: "https://x", max_retries: 3, strict_mode: true, tags: ["a", "b"] }}
        onSave={vi.fn()}
      />,
    );

    expect(screen.getByLabelText("npm_upstream_url")).toHaveValue("https://x");
    expect(screen.getByLabelText("max_retries")).toHaveValue(3);
    expect(screen.getByRole("switch", { name: "strict_mode" })).toHaveAttribute("aria-checked", "true");
    expect(screen.getByLabelText("tags")).toHaveValue(JSON.stringify(["a", "b"], null, 2));
  });

  it("excludes keys already owned by another section", () => {
    render(
      <EffectiveSettingsForm
        settings={{ disabled_ecosystems: ["npm"], npm_upstream_url: "https://x" }}
        excludeKeys={["disabled_ecosystems"]}
        onSave={vi.fn()}
      />,
    );

    expect(screen.queryByLabelText("disabled_ecosystems")).not.toBeInTheDocument();
    expect(screen.getByLabelText("npm_upstream_url")).toBeInTheDocument();
  });

  it("saves edited values, including a flipped boolean", () => {
    const onSave = vi.fn();
    render(
      <EffectiveSettingsForm settings={{ npm_upstream_url: "https://x", strict_mode: false }} onSave={onSave} />,
    );

    fireEvent.change(screen.getByLabelText("npm_upstream_url"), {
      target: { value: "https://y" },
    });
    fireEvent.click(screen.getByRole("switch", { name: "strict_mode" }));
    fireEvent.click(screen.getByRole("button", { name: "Save settings" }));

    expect(onSave).toHaveBeenCalledWith({ npm_upstream_url: "https://y", strict_mode: true });
  });

  it("blocks saving on invalid JSON in a fallback field, instead of silently dropping it", () => {
    const onSave = vi.fn();
    render(<EffectiveSettingsForm settings={{ tags: ["a"] }} onSave={onSave} />);

    fireEvent.change(screen.getByLabelText("tags"), { target: { value: "{not json" } });
    fireEvent.click(screen.getByRole("button", { name: "Save settings" }));

    expect(onSave).not.toHaveBeenCalled();
    expect(screen.getByText("Invalid JSON")).toBeInTheDocument();
  });

  it("adds a brand-new key (defaulting to a text field) and includes it on save", () => {
    // The type <Select> itself isn't driven open here — same "not worth
    // it" tradeoff other tests in this app take with Radix Select in
    // jsdom — so this covers the default type (Text) rather than
    // switching to Toggle/Number/JSON first.
    const onSave = vi.fn();
    render(<EffectiveSettingsForm settings={{}} onSave={onSave} />);

    fireEvent.change(screen.getByLabelText("Add a setting"), {
      target: { value: "new_flag" },
    });
    fireEvent.click(screen.getByRole("button", { name: "Add" }));

    const field = screen.getByLabelText("new_flag");
    expect(field).toBeInTheDocument();
    fireEvent.change(field, { target: { value: "hello" } });
    fireEvent.click(screen.getByRole("button", { name: "Save settings" }));
    expect(onSave).toHaveBeenCalledWith({ new_flag: "hello" });
  });

  it("removes a key so it's dropped from what gets saved", () => {
    const onSave = vi.fn();
    render(<EffectiveSettingsForm settings={{ npm_upstream_url: "https://x", max_retries: 3 }} onSave={onSave} />);

    fireEvent.click(screen.getByRole("button", { name: "Remove npm_upstream_url" }));
    fireEvent.click(screen.getByRole("button", { name: "Save settings" }));

    expect(onSave).toHaveBeenCalledWith({ max_retries: 3 });
  });

  it("renders read-only with a reason, and hides every mutating control, when disabled", () => {
    render(
      <EffectiveSettingsForm
        settings={{ npm_upstream_url: "https://x" }}
        onSave={vi.fn()}
        disabled
        disabledReason="Read-only — switch tenants to change these."
      />,
    );

    expect(screen.getByText("Read-only — switch tenants to change these.")).toBeInTheDocument();
    expect(screen.getByLabelText("npm_upstream_url")).toBeDisabled();
    expect(screen.queryByRole("button", { name: "Save settings" })).not.toBeInTheDocument();
    expect(screen.queryByLabelText("Add a setting")).not.toBeInTheDocument();
  });
});
