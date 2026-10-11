import { screen } from "@testing-library/react";
import { describe, expect, it } from "vitest";

import { axe, renderWithProviders } from "@/test/render";

import { JOB_STATES } from "../../lib/types-jobs";
import { JobStatePill } from "./job-state-pill";

const WORDS: Record<string, string> = {
  pending: "Pending",
  scheduled: "Scheduled",
  available: "Available",
  running: "Running",
  retryable: "Retrying",
  completed: "Completed",
  cancelled: "Cancelled",
  discarded: "Discarded",
};

describe("JobStatePill", () => {
  it.each(JOB_STATES)("shows the word for %s", (state) => {
    renderWithProviders(<JobStatePill state={state} />);
    const pill = screen.getByText(WORDS[state] ?? "");
    expect(pill).toHaveAttribute("data-slot", "job-state-pill");
    expect(pill).toHaveAttribute("data-state", state);
  });

  it("carries the tone of the state", () => {
    const { rerender } = renderWithProviders(
      <JobStatePill state="discarded" />,
    );
    expect(screen.getByText("Discarded")).toHaveAttribute(
      "data-tone",
      "danger",
    );
    rerender(<JobStatePill state="completed" />);
    expect(screen.getByText("Completed")).toHaveAttribute(
      "data-tone",
      "success",
    );
    rerender(<JobStatePill state="retryable" />);
    expect(screen.getByText("Retrying")).toHaveAttribute(
      "data-tone",
      "warning",
    );
  });

  it("shows a state it has no word for as it is, in a neutral tone", () => {
    renderWithProviders(<JobStatePill state="paused-ish" />);
    expect(screen.getByText("paused-ish")).toHaveAttribute(
      "data-tone",
      "neutral",
    );
  });

  it("has no accessibility violations in any state", async () => {
    const { container } = renderWithProviders(
      <div>
        {JOB_STATES.map((s) => (
          <JobStatePill key={s} state={s} />
        ))}
      </div>,
    );
    expect(await axe(container)).toHaveNoViolations();
  });
});
