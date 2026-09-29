import { RuleTester } from "eslint";
import { afterAll, describe, it } from "vitest";

import plugin from "./index.js";

RuleTester.describe = describe;
RuleTester.it = it;
RuleTester.afterAll = afterAll;

const tester = new RuleTester({
  languageOptions: {
    ecmaVersion: 2022,
    sourceType: "module",
    parserOptions: { ecmaFeatures: { jsx: true } },
  },
});
const r = (name) => plugin.rules[name];

tester.run("no-dark-variant", r("no-dark-variant"), {
  valid: [`const c = "bg-bg-surface theme-dark:bg-bg-raised";`],
  invalid: [{ code: `const c = "p-2 dark:bg-bg-raised";`, errors: 1 }],
});
tester.run("no-raw-color", r("no-raw-color"), {
  valid: [
    `const c = "bg-bg-surface text-fg-muted forced-colors:border-[CanvasText]";`,
    `const c = "var(--brand)"; const id = "#root-x";`,
  ],
  invalid: [
    { code: `const c = "#fff";`, errors: 1 },
    { code: `const c = "bg-[#0A6F82]";`, errors: 1 },
    { code: `const c = "rgb(1 2 3)";`, errors: 1 },
    { code: `const c = "hover:bg-red-500";`, errors: 1 },
    { code: `const c = "text-white";`, errors: 1 },
  ],
});
tester.run("no-numeric-z", r("no-numeric-z"), {
  valid: [`const c = "z-menu z-dialog";`],
  invalid: [
    { code: `const c = "z-40";`, errors: 1 },
    { code: `const c = "z-[999]";`, errors: 1 },
    { code: `const s = { zIndex: 10 };`, errors: 1 },
  ],
});
tester.run("type-style-alone", r("type-style-alone"), {
  valid: [
    `const c = "text-body-strong text-fg-muted"; const d = "text-mono ligatures-none";`,
  ],
  invalid: [
    { code: `const c = "text-body font-semibold";`, errors: 1 },
    { code: `const c = "text-small tabular-nums";`, errors: 1 },
  ],
});
tester.run("no-viewport-breakpoint", r("no-viewport-breakpoint"), {
  valid: [
    `const c = "@cq-md/vp:grid @max-cq-sm/vp:hidden pointer-coarse:hidden";`,
  ],
  invalid: [
    { code: `const c = "md:flex";`, errors: 1 },
    { code: `const c = "hover:lg:p-4";`, errors: 1 },
    { code: `const q = "@media (max-width: 600px)";`, errors: 1 },
  ],
});
tester.run("named-container-query", r("named-container-query"), {
  valid: [
    `const c = "@max-cq-sm/vp:hidden @container/x-toolbar @max-[400px]/x-datetime-trigger:p-2";`,
  ],
  invalid: [
    { code: `const c = "@max-cq-sm:hidden";`, errors: 1 },
    { code: `const c = "@container";`, errors: 1 },
  ],
});
tester.run("space-scale", r("space-scale"), {
  valid: [`const c = "p-3 gap-x-4 mt-16 -mx-2 gap-px w-7 pb-safe-4";`],
  invalid: [
    { code: `const c = "p-7";`, errors: 1 },
    { code: `const c = "gap-9";`, errors: 1 },
    { code: `const c = "px-[5px]";`, errors: 1 },
  ],
});
tester.run("no-transform-layout", r("no-transform-layout"), {
  valid: [`const c = "absolute inset-0 grid place-items-center";`],
  invalid: [
    { code: `const c = "absolute top-1/2 -translate-y-1/2";`, errors: 1 },
    { code: `const s = { transform: "rotate(1deg)" };`, errors: 1 },
  ],
});
tester.run("no-secret-announce", r("no-secret-announce"), {
  valid: [`announce("Copied"); announce(\`\${count} results\`);`],
  invalid: [
    { code: `announce(secretValue);`, errors: 1 },
    {
      code: `const say = useAnnounce(); say(\`Token \${token.value} created\`);`,
      errors: 1,
    },
    { code: `ctx.announce(field.password);`, errors: 1 },
  ],
});
tester.run("no-em-dash", r("no-em-dash"), {
  valid: [`// a comma, not a dash\nconst x = "a - b";`],
  invalid: [
    { code: `const x = "a \u2014 b";`, errors: 1 },
    { code: `// \u2014 note\nconst y = 1;`, errors: 1 },
  ],
});
tester.run("no-jsx-literal", r("no-jsx-literal"), {
  valid: [`const a = <b>{label}</b>; const c = <i aria-label={l}>+</i>;`],
  invalid: [
    { code: `const a = <b>Copy</b>;`, errors: 1 },
    { code: `const a = <button aria-label="Close" />;`, errors: 1 },
  ],
});
tester.run("icon-size", r("icon-size"), {
  valid: [
    `const a = <Icon name="x" size={20} />; const b = <Icon name="x" size={s} />; const c = <EcosystemGlyph size={12} />;`,
  ],
  invalid: [
    { code: `const a = <Icon name="x" size={14} />;`, errors: 1 },
    {
      code: `const a = <VerdictIcon verdict="allowed" size={48} />;`,
      errors: 1,
    },
    { code: `const a = <EcosystemGlyph size={18} />;`, errors: 1 },
  ],
});
tester.run("no-icon-color", r("no-icon-color"), {
  valid: [
    `const a = <Icon name="x" className="ms-2 shrink-0" />; const b = <span className="text-fg-muted" />;`,
  ],
  invalid: [
    {
      code: `const a = <Icon name="x" className="text-verdict-block" />;`,
      errors: 1,
    },
    { code: `const a = <Icon name="x" fill="red" />;`, errors: 1 },
    {
      code: `const a = <Icon name="x" className={cn("ms-2", "stroke-2")} />;`,
      errors: 1,
    },
  ],
});
tester.run("icon-registry", r("icon-registry"), {
  valid: [
    {
      code: `import { Copy } from "lucide-react";`,
      filename: "/repo/web-new/src/components/icon/registry.ts",
    },
    {
      code: `import { siNpm } from "simple-icons";`,
      filename: "/repo/web-new/src/components/icon/ecosystems.ts",
    },
  ],
  invalid: [
    {
      code: `import { Copy } from "lucide-react";`,
      filename: "/repo/web-new/src/components/button/button.tsx",
      errors: 1,
    },
    {
      code: `import * as L from "lucide-react";`,
      filename: "/repo/web-new/src/components/icon/registry.ts",
      errors: 1,
    },
    {
      code: `import { siGo } from "simple-icons";`,
      filename: "/repo/web-new/src/components/card/card.tsx",
      errors: 1,
    },
  ],
});
tester.run("ecosystem-glyph-scope", r("ecosystem-glyph-scope"), {
  valid: [
    {
      code: `import { EcosystemGlyph } from "@/components/icon";`,
      filename: "/r/src/components/ecosystem-tile/ecosystem-tile.tsx",
    },
  ],
  invalid: [
    {
      code: `import { EcosystemGlyph } from "@/components/icon";`,
      filename: "/r/src/components/card/card.tsx",
      errors: 1,
    },
  ],
});
tester.run("verdict-glyph-scope", r("verdict-glyph-scope"), {
  valid: [
    {
      code: `import { VerdictIcon } from "@/components/icon";`,
      filename: "/r/src/components/verdict-pill/verdict-pill.tsx",
    },
    {
      code: `import { VerdictIcon } from "@/components/icon";`,
      filename: "/r/src/components/stat-tile/stat-tile.tsx",
    },
    {
      code: `import { VerdictIcon } from "@/components/icon";`,
      filename: "/r/src/components/count-badge/count-badge.tsx",
    },
  ],
  invalid: [
    {
      code: `import { VerdictIcon } from "@/components/icon";`,
      filename: "/r/src/components/wizard/wizard.tsx",
      errors: 1,
    },
  ],
});

tester.run("sticky-allowlist", r("sticky-allowlist"), {
  valid: [
    `const c = "relative top-0 stickyish";`,
    {
      code: `const c = "sticky top-sticky"; const s = { position: "fixed" };`,
      filename: "/repo/src/components/sticky-regions/sticky-regions.tsx",
    },
    {
      code: `const c = "fixed inset-0";`,
      filename: "/repo/src/components/dialog/dialog.tsx",
    },
    {
      code: `const c = "sticky top-2";`,
      filename: "/repo/src/components/anchor-nav/anchor-nav.tsx",
    },
  ],
  invalid: [
    {
      code: `const c = "sticky top-0";`,
      filename: "/repo/src/components/card/card.tsx",
      errors: 1,
    },
    {
      code: `const c = "p-2 md:fixed";`,
      filename: "/repo/src/components/tabs/tabs.tsx",
      errors: 1,
    },
    {
      code: `const s = { position: "sticky" };`,
      filename: "/repo/src/components/card/card.tsx",
      errors: 1,
    },
    {
      code: `const s = "position: fixed; top: 0";`,
      filename: "/repo/src/components/card/card.tsx",
      errors: 1,
    },
  ],
});
tester.run("no-vh", r("no-vh"), {
  valid: [
    `const c = "max-h-[40dvh] h-[100svh] min-h-dvh";`,
    `const s = "calc(var(--x) * 1dvh)";`,
  ],
  invalid: [
    { code: `const c = "h-[100vh]";`, errors: 1 },
    { code: `const c = "h-screen";`, errors: 1 },
    { code: `const c = "min-h-screen";`, errors: 1 },
    { code: `const c = "max-h-[80lvh]";`, errors: 1 },
    { code: `const s = "height: calc(100vh - 40px)";`, errors: 1 },
  ],
});

tester.run("no-container-fixed", r("no-container-fixed"), {
  valid: [
    `const c = "relative @container/x-card grid";`,
    `const c = "fixed inset-0";`,
    {
      code: `const c = "fixed inset-0 @container/vp";`,
      filename: "/r/src/components/overlay-stack/overlay-stack.tsx",
    },
  ],
  invalid: [
    {
      code: `const a = "@container/x-bar"; const b = "fixed bottom-0";`,
      errors: 1,
    },
    {
      code: `const s = { containerType: "inline-size", position: "fixed" };`,
      errors: 1,
    },
  ],
});

tester.run("no-literal-shortcut", r("no-literal-shortcut"), {
  valid: [
    { code: `const a = <Kbd shortcut="palette.open" />;` },
    { code: `const a = <p>Press the plus button</p>;` },
  ],
  invalid: [
    { code: `const a = <p>Press Ctrl+K to search</p>;`, errors: 1 },
    { code: `const a = <b title="\u2318K" />;`, errors: 1 },
    { code: `const a = <p>{"Cmd + Enter"}</p>;`, errors: 1 },
  ],
});

tester.run("field-label", r("field-label"), {
  valid: [
    { code: `const a = <FieldLabel>Upstream URL</FieldLabel>;` },
    { code: `const a = <FieldLabel>Display name</FieldLabel>;` },
  ],
  invalid: [
    { code: `const a = <FieldLabel>Name:</FieldLabel>;`, errors: 1 },
    {
      code: `const a = <FieldLabel>Upstream Registry Address</FieldLabel>;`,
      errors: 1,
    },
    {
      code: "const a = <FieldLabel>" + "a".repeat(41) + "</FieldLabel>;",
      errors: 1,
    },
  ],
});

tester.run("no-secret-textarea", r("no-secret-textarea"), {
  valid: [{ code: `const a = <Textarea name="notes" />;` }],
  invalid: [
    { code: `const a = <Textarea name="api_key" />;`, errors: 1 },
    { code: `const a = <TextareaControl id="Password" />;`, errors: 1 },
  ],
});
