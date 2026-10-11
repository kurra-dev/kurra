import { describe, expect, it } from "vitest";
import { screen } from "@testing-library/react";

import { renderWithProviders } from "@/test/render";
import { untranslatedText } from "@/test/pseudo";

import { Tree, type TreeNode } from "./index";

const nested = (depth: number): TreeNode => ({
  id: `n${depth}`,
  label: `node-${depth}`,
  trailing: {
    kind: "count",
    count: 3,
    unit: { one: "ũñïţ", other: "ũñïţš" },
  },
  ...(depth < 8 ? { children: [nested(depth + 1)] } : {}),
});

const nodes: readonly TreeNode[] = [
  nested(1),
  {
    id: "broken",
    label: "broken-node",
    childrenStatus: "error",
    childrenError: { message: "Ƒåïłéď", onRetry: () => undefined },
  },
];

const allow = [/^node-\d/, /^broken-node/];

describe("tree view under the pseudo-locale", () => {
  it("renders item names, the depth marker and the retry button from the catalog", async () => {
    const { container } = renderWithProviders(
      <Tree
        aria-label="Ťŕééé"
        nodes={nodes}
        defaultExpanded={[
          "n1",
          "n2",
          "n3",
          "n4",
          "n5",
          "n6",
          "n7",
          "n8",
          "broken",
        ]}
      />,
      { locale: "en-XA" },
    );
    await screen.findByRole("tree");
    expect(untranslatedText(container, { allow })).toEqual([]);
    expect(
      screen.getAllByRole("treeitem", { name: /node-8/ }).length,
    ).toBeGreaterThan(0);
  });
});
