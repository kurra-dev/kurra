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
    {
      code: `const c = "sticky top-0";`,
      filename: "/repo/src/components/shell/shell.variants.ts",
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

tester.run("no-fixed-position", r("no-fixed-position"), {
  valid: [
    `const c = "relative top-0 stickyish";`,
    ...[
      "bulk-bar",
      "form-layout",
      "toast",
      "overlay-stack",
      "sticky-regions",
    ].map((slug) => ({
      code: `const c = "sticky bottom-0"; const s = { position: "fixed" };`,
      filename: `/repo/src/components/${slug}/${slug}.tsx`,
    })),
  ],
  invalid: [
    {
      code: `const c = "fixed bottom-4 right-4 rounded-pill";`,
      filename: "/repo/src/components/card/card.tsx",
      errors: 1,
    },
    {
      code: `const c = "size-14 rounded-pill fixed";`,
      filename: "/repo/src/components/card/card.tsx",
      errors: 1,
    },
    {
      code: `const s = "position: fixed; right: 16px";`,
      filename: "/repo/src/components/card/card.tsx",
      errors: 1,
    },
    {
      code: `const c = "md:sticky top-0";`,
      filename: "/repo/src/components/tabs/tabs.tsx",
      errors: 1,
    },
  ],
});

tester.run("no-100vh", r("no-100vh"), {
  valid: [`const c = "h-dvh min-h-[100svh]";`],
  invalid: [
    { code: `const c = "h-[100vh]";`, errors: 1 },
    { code: `const c = "min-h-screen";`, errors: 1 },
  ],
});

tester.run("primary-in-header", r("primary-in-header"), {
  valid: [
    { code: `const a = <Button variant="primary">Add upstream</Button>;` },
    {
      code: `const a = <div className="sticky top-0"><Button variant="primary">Save</Button></div>;`,
    },
    {
      code: `const a = <div className="fixed bottom-0 right-0 rounded-pill"><Button variant="secondary">Help</Button></div>;`,
    },
  ],
  invalid: [
    {
      code: `const a = <div className="fixed bottom-4 right-4"><Button variant="primary" className="rounded-pill">Add</Button></div>;`,
      errors: 1,
    },
    {
      code: `const a = <Button variant="primary" className="absolute right-4 bottom-4 size-14">Add</Button>;`,
      errors: 1,
    },
    {
      code: `const a = <section className={cn("relative", "absolute bottom-6 right-6 rounded-pill")}><p/><Button variant="primary">Go</Button></section>;`,
      errors: 1,
    },
  ],
});

tester.run("no-nested-copy", r("no-nested-copy"), {
  valid: [
    {
      code: `const a = <div><code>{digest}</code><CopyControl value={digest} noun="digest" /></div>;`,
    },
    {
      code: `const a = <Popover><PopoverTrigger>Open</PopoverTrigger><PopoverContent><CopyControl value="x" noun="x" /></PopoverContent></Popover>;`,
    },
  ],
  invalid: [
    {
      code: `const a = <Link href="/x"><CopyControl value="x" noun="x" /></Link>;`,
      errors: 1,
    },
    {
      code: `const a = <button><span><CopyControl value="x" noun="x" /></span></button>;`,
      errors: 1,
    },
    {
      code: `const a = <DropdownMenuItem><CopyControl value="x" noun="x" /></DropdownMenuItem>;`,
      errors: 1,
    },
    {
      code: `const a = <div role="option"><CopyControl value="x" noun="x" /></div>;`,
      errors: 1,
    },
    {
      code: `const a = <PopoverTrigger asChild><CopyControl value="x" noun="x" /></PopoverTrigger>;`,
      errors: 1,
    },
  ],
});

tester.run("no-secret-copy", r("no-secret-copy"), {
  valid: [
    {
      code: `const a = <SecretCopyScope><CopyControl secret value={v} noun="token" /></SecretCopyScope>;`,
    },
    { code: `const a = <CopyControl value="sha256:ab" noun="digest" />;` },
    { code: `const a = <CopyControl secret={false} value="x" noun="x" />;` },
  ],
  invalid: [
    {
      code: `const a = <CopyControl secret value={v} noun="token" />;`,
      errors: 1,
    },
    {
      code: `const a = <div><CopyControl secret={true} value={v} noun="token" /></div>;`,
      errors: 1,
    },
    {
      code: `const a = <div data-secret><CopyControl value={v} noun="token" /></div>;`,
      errors: 1,
    },
  ],
});

tester.run("solid-danger-confirm-only", r("solid-danger-confirm-only"), {
  valid: [
    {
      code: `const c = "bg-danger-solid text-on-danger hover:bg-danger-solid-hover";`,
      filename: "/repo/src/components/button/button.variants.ts",
    },
    {
      code: `const a = <Button variant="danger-solid">Delete upstream</Button>;`,
      filename: "/repo/src/components/confirm-dialog/confirm-dialog.tsx",
    },
    {
      code: `const a = <Button variant="danger">Revoke</Button>; const c = "text-danger";`,
      filename: "/repo/src/components/card/card.tsx",
    },
  ],
  invalid: [
    {
      code: `const c = "bg-danger-solid text-on-danger";`,
      filename: "/repo/src/components/card/card.tsx",
      errors: 1,
    },
    {
      code: `const c = "hover:bg-danger-solid-hover";`,
      filename: "/repo/src/components/dialog/dialog.tsx",
      errors: 1,
    },
    {
      code: `const a = <Button variant="danger-solid">Delete</Button>;`,
      filename: "/repo/src/components/card/card.tsx",
      errors: 1,
    },
  ],
});

tester.run("no-split-in-footer", r("no-split-in-footer"), {
  valid: [
    {
      code: `const a = <DialogFooter><Button>Cancel</Button><Button variant="primary">Save</Button></DialogFooter>;`,
    },
    {
      code: `const a = <PageHeader><SplitButton onPrimary={f} items={i} /></PageHeader>;`,
    },
  ],
  invalid: [
    {
      code: `const a = <DialogFooter><SplitButton onPrimary={f} items={i} /></DialogFooter>;`,
      errors: 1,
    },
    {
      code: `const a = <DrawerFooter><div><SplitButton onPrimary={f} items={i} /></div></DrawerFooter>;`,
      errors: 1,
    },
    {
      code: `const a = <div data-slot="dialog-footer"><SplitButton onPrimary={f} items={i} /></div>;`,
      errors: 1,
    },
  ],
});

tester.run("one-split-per-view", r("one-split-per-view"), {
  valid: [
    { code: `const a = <div><SplitButton onPrimary={f} items={i} /></div>;` },
    {
      code: `const a = <div>{wide ? <SplitButton onPrimary={f} items={i} /> : <SplitButton onPrimary={g} items={i} />}</div>;`,
    },
  ],
  invalid: [
    {
      code: `const a = <div><SplitButton onPrimary={f} items={i} /><SplitButton onPrimary={g} items={i} /></div>;`,
      errors: 1,
    },
    {
      code: `const a = <main><header><SplitButton onPrimary={f} items={i} /></header><section><SplitButton onPrimary={g} items={i} /></section></main>;`,
      errors: 1,
    },
  ],
});

tester.run("no-nested-table", r("no-nested-table"), {
  valid: [
    { code: `const a = <Card><DescriptionList /></Card>;` },
    { code: `const a = <div><Table columns={c} rows={r} /></div>;` },
  ],
  invalid: [
    {
      code: `const a = <Card><Table columns={c} rows={r} /></Card>;`,
      errors: 1,
    },
    {
      code: `const a = <Table columns={c} rows={r} detail={<Table columns={c} rows={r} />} />;`,
      errors: 1,
    },
    {
      code: `const a = <table><tbody><tr><td><table /></td></tr></tbody></table>;`,
      errors: 1,
    },
  ],
});

tester.run("icon-meaning", r("icon-meaning"), {
  valid: [
    {
      code: `const a = <IconButton aria-label="Copy digest"><Icon name="copy" size={16} /></IconButton>;`,
    },
    {
      code: `const a = <IconButton aria-label="Revoke token ci"><Icon name="delete" size={16} /></IconButton>;`,
    },
    {
      code: `const a = <IconButton aria-label="Remove lodash"><Icon name="close" size={12} /></IconButton>;`,
    },
    {
      code: `const a = <IconButton aria-label="Copied"><Icon name="check" size={16} /></IconButton>;`,
    },
  ],
  invalid: [
    {
      code: `const a = <IconButton aria-label="Copy digest"><Icon name="delete" size={16} /></IconButton>;`,
      errors: 2,
    },
    {
      code: `const a = <IconButton aria-label="Delete upstream"><Icon name="edit" size={16} /></IconButton>;`,
      errors: 2,
    },
    {
      code: `const a = <IconButton aria-label="More actions"><Icon name="copy" size={16} /></IconButton>;`,
      errors: 1,
    },
    {
      code: `const a = <IconButton aria-label="Edit name"><Icon name="more" size={16} /></IconButton>;`,
      errors: 1,
    },
  ],
});

tester.run("danger-last", r("danger-last"), {
  valid: [
    {
      code: `const a = <div><IconButton aria-label="Copy"><Icon name="copy" /></IconButton><IconButton variant="danger" aria-label="Delete"><Icon name="delete" /></IconButton></div>;`,
    },
    {
      code: `const a = <div><IconButton variant="danger" aria-label="Delete"><Icon name="delete" /></IconButton><Button>Save</Button></div>;`,
    },
  ],
  invalid: [
    {
      code: `const a = <div><IconButton variant="danger" aria-label="Delete"><Icon name="delete" /></IconButton><IconButton aria-label="Copy"><Icon name="copy" /></IconButton></div>;`,
      errors: 1,
    },
    {
      code: `const a = <div><IconButton variant="danger" aria-label="Delete"/><span/><IconButton aria-label="Edit"/></div>;`,
      errors: 1,
    },
  ],
});

tester.run("no-hover-only", r("no-hover-only"), {
  valid: [
    `const c = "opacity-0 group-hover/row:opacity-100 group-focus-within/row:opacity-100 pointer-coarse:opacity-100";`,
    `const c = "opacity-50 hover:opacity-100";`,
    `const c = ["opacity-0 group-hover/row:opacity-100 focus-visible:opacity-100", "pointer-coarse:opacity-100"].join(" ");`,
    `const c = "opacity-0";`,
  ],
  invalid: [
    { code: `const c = "opacity-0 group-hover:opacity-100";`, errors: 1 },
    { code: `const c = "invisible group-hover:visible";`, errors: 1 },
    {
      code: `const c = "opacity-0 group-hover/row:opacity-100 group-focus-within/row:opacity-100";`,
      errors: 1,
    },
    {
      code: `const c = "opacity-0 hover:opacity-100 pointer-coarse:opacity-100";`,
      errors: 1,
    },
  ],
});

tester.run("no-verdict-token-in-control", r("no-verdict-token-in-control"), {
  valid: [
    {
      code: `const c = "data-[state=on]:bg-brand-tint data-[state=on]:text-brand data-[state=on]:border-brand";`,
      filename: "/repo/src/components/toggle-button/toggle-button.variants.ts",
    },
    {
      code: `const c = "text-verdict-block";`,
      filename: "/repo/src/components/verdict-pill/verdict-pill.variants.ts",
    },
  ],
  invalid: [
    {
      code: `const c = "data-[state=on]:bg-verdict-block-bg data-[state=on]:text-verdict-block";`,
      filename: "/repo/src/components/toggle-button/toggle-button.variants.ts",
      errors: 2,
    },
    {
      code: `const a = <button data-verdict="blocked" />;`,
      filename: "/repo/src/components/toggle-button/toggle-button.tsx",
      errors: 1,
    },
    {
      code: `const c = "border-verdict-quarantine";`,
      filename:
        "/repo/src/components/segmented-control/segmented-control.variants.ts",
      errors: 1,
    },
  ],
});

tester.run("one-verdict-pill-per-row", r("one-verdict-pill-per-row"), {
  valid: [
    { code: `const a = <li><VerdictPill verdict="allowed" /></li>;` },
    {
      code: `const a = <li>{blocked ? <VerdictPill verdict="blocked" reason="x" /> : <VerdictPill verdict="allowed" />}</li>;`,
    },
    {
      code: `const a = <ul><li><VerdictPill verdict="allowed" /></li><li><VerdictPill verdict="blocked" reason="x" /></li></ul>;`,
    },
  ],
  invalid: [
    {
      code: `const a = <li><VerdictPill verdict="allowed" /><span><VerdictPill verdict="blocked" reason="x" /></span></li>;`,
      errors: 1,
    },
    {
      code: `const a = <div role="row"><VerdictPill verdict="allowed" /><VerdictPill verdict="scanning" /></div>;`,
      errors: 1,
    },
    {
      code: `const a = <article><VerdictPill verdict="allowed" />{x && <VerdictPill verdict="blocked" reason="y" />}</article>;`,
      errors: 1,
    },
  ],
});
