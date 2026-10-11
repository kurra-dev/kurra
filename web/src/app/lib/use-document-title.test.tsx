import { renderHook } from "@testing-library/react";
import { afterEach, describe, expect, it } from "vitest";

import { useDocumentTitle } from "./use-document-title";

afterEach(() => {
  document.title = "";
});

describe("useDocumentTitle", () => {
  it("sets the title while mounted and puts the previous one back", () => {
    document.title = "kurra";
    const { unmount } = renderHook(() => useDocumentTitle("Members | kurra"));
    expect(document.title).toBe("Members | kurra");
    unmount();
    expect(document.title).toBe("kurra");
  });

  it("follows a changing title", () => {
    document.title = "kurra";
    const { rerender, unmount } = renderHook(
      ({ title }) => useDocumentTitle(title),
      { initialProps: { title: "Mirrors | kurra" } },
    );
    expect(document.title).toBe("Mirrors | kurra");
    rerender({ title: "Edit Debian | kurra" });
    expect(document.title).toBe("Edit Debian | kurra");
    unmount();
    expect(document.title).toBe("kurra");
  });
});
