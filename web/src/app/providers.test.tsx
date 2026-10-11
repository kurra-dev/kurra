import { renderHook } from "@testing-library/react";
import { describe, expect, it } from "vitest";

import { useShortcutRegistry } from "@/components/keyboard-shortcut-sheet";
import { I18nProvider } from "@/lib/i18n";

import { DesignSystemProviders } from "./providers";

describe("DesignSystemProviders", () => {
  it("lists only keys the console binds: no page keys from the design-system governance component", () => {
    const { result } = renderHook(() => useShortcutRegistry(), {
      wrapper: ({ children }) => (
        <I18nProvider locale="en">
          <DesignSystemProviders pathname="/">{children}</DesignSystemProviders>
        </I18nProvider>
      ),
    });
    expect(result.current.otherPages).toEqual([]);
    const rows = result.current.open.flatMap((group) => group.rows);
    expect(rows.map((row) => row.id)).toContain("go-registry");
    expect(rows.map((row) => row.id)).not.toContain("governance-approve");
  });
});
