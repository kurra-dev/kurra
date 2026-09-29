// kurra: the lint rules the design-system contracts and the Tailwind token map section 13 ask for,
// implemented as cheap AST and class-string checks. Skipped rules are listed in CONTRIBUTING.md.
import { TYPE_STYLES, onStrings, tokensOf } from "./classes.js";

const rule = (description, messages, create) => ({
  meta: { type: "problem", docs: { description }, messages, schema: [] },
  create,
});

const NAMED_COLORS =
  "slate|gray|zinc|neutral|stone|red|orange|amber|yellow|lime|green|emerald|teal|cyan|sky|blue|indigo|violet|purple|fuchsia|pink|rose";
const PALETTE_CLASS = new RegExp(
  `(^|[\\s:])-?(bg|text|border|ring|fill|stroke|from|via|to|outline|divide|decoration|accent|caret|shadow)-(${NAMED_COLORS}|white|black)(-\\d{2,3})?(\\/\\d+)?(?=$|\\s)`,
);
const HEX = /(^|[\s[(,:=#])#[0-9a-fA-F]{3,8}(?![0-9a-zA-Z])/;
const FUNC_COLOR = /\b(rgba?|hsla?|hwb|oklch|oklab|lab|lch|color)\(/i;

const SPACE_STEPS = new Set([
  "0",
  "1",
  "2",
  "3",
  "4",
  "5",
  "6",
  "8",
  "10",
  "12",
  "16",
]);
const SPACE_PREFIX =
  "p|px|py|pt|pr|pb|pl|ps|pe|m|mx|my|mt|mr|mb|ml|ms|me|gap|gap-x|gap-y|space-x|space-y|inset|inset-x|inset-y|top|right|bottom|left|start|end";
const SPACE_NUM = new RegExp(`^-?(${SPACE_PREFIX})-(\\d+(?:\\.\\d+)?)$`);
const SPACE_ARBITRARY = new RegExp(
  `^-?(${SPACE_PREFIX})-\\[\\d+(?:\\.\\d+)?(?:px|rem|em)\\]$`,
);

const ICON_COMPONENTS = new Set([
  "Icon",
  "VerdictIcon",
  "CacheStateIcon",
  "EcosystemGlyph",
]);
const ICON_SIZES = {
  Icon: [12, 16, 18, 20, 48],
  VerdictIcon: [12, 16, 18, 20],
  CacheStateIcon: [12, 16, 18, 20],
  EcosystemGlyph: [12, 16, 20],
};
const SECRET_NAME =
  /(secret|password|passphrase|credential|api_?key|private_?key|token)/i;

const fileOf = (context) => context.filename.replaceAll("\\", "/");

const rules = {
  "no-dark-variant": rule(
    "No Tailwind `dark:` variant: tokens already change per data-theme.",
    {
      dark: "Do not use `dark:` ({{token}}). Tokens change value with data-theme; use theme-dark: only for a non-token case (G-09).",
    },
    (context) =>
      onStrings((text, node) => {
        for (const t of tokensOf(text)) {
          if (t.variants.includes("dark"))
            context.report({ node, messageId: "dark", data: { token: t.raw } });
        }
      }),
  ),

  "no-raw-color": rule(
    "No hex, rgb(), hsl() or palette class: tokens only (G-01).",
    {
      raw: "Raw color `{{value}}`. Use a token utility or var(--token) (G-01). CSS system colors are allowed.",
    },
    (context) =>
      onStrings((text, node) => {
        // `--bg-x: #fff` style declarations are values, not class names: the same regexes apply.
        const hit =
          HEX.exec(text) ?? FUNC_COLOR.exec(text) ?? PALETTE_CLASS.exec(text);
        if (hit)
          context.report({
            node,
            messageId: "raw",
            data: { value: hit[0].trim() },
          });
      }),
  ),

  "no-numeric-z": rule(
    "No numeric z-index: layer tokens only (G-23).",
    {
      z: "Numeric z-index `{{value}}`. Use a layer token utility (z-menu, z-dialog, ...) (G-23).",
    },
    (context) => ({
      ...onStrings((text, node) => {
        for (const t of tokensOf(text)) {
          if (/^-?z-(\d+|\[.+\])$/.test(t.utility))
            context.report({ node, messageId: "z", data: { value: t.raw } });
        }
      }),
      Property(node) {
        const key = node.key.name ?? node.key.value;
        if (
          key === "zIndex" &&
          node.value.type === "Literal" &&
          typeof node.value.value === "number"
        ) {
          context.report({
            node,
            messageId: "z",
            data: { value: `zIndex: ${node.value.value}` },
          });
        }
      },
    }),
  ),

  "type-style-alone": rule(
    "A type-style utility is a `font` shorthand: never combine it with font weight or tabular-nums.",
    {
      combo:
        "`{{style}}` sets the whole font; do not combine it with `{{other}}` (use text-body-strong, or text-mono for figures).",
    },
    (context) =>
      onStrings((text, node) => {
        const toks = tokensOf(text);
        const style = toks.find((t) => TYPE_STYLES.has(t.utility));
        if (!style) return;
        const other = toks.find(
          (t) =>
            /^font-(thin|extralight|light|normal|medium|semibold|bold|extrabold|black)$/.test(
              t.utility,
            ) ||
            /^(tabular-nums|proportional-nums|lining-nums|oldstyle-nums|normal-nums)$/.test(
              t.utility,
            ),
        );
        if (other)
          context.report({
            node,
            messageId: "combo",
            data: { style: style.utility, other: other.utility },
          });
      }),
  ),

  "no-viewport-breakpoint": rule(
    "Layout never keys off the viewport: no sm:/md:/lg: and no width media queries (CC-62).",
    {
      bp: "Viewport breakpoint `{{value}}`. Use a named container query (@cq-md/vp:) (CC-62).",
    },
    (context) =>
      onStrings((text, node) => {
        for (const t of tokensOf(text)) {
          const bad = t.variants.find((v) =>
            /^(max-)?(sm|md|lg|xl|2xl)$/.test(v),
          );
          if (bad)
            context.report({ node, messageId: "bp", data: { value: t.raw } });
        }
        if (/@media\s*\(\s*(min|max)-width/.test(text)) {
          context.report({
            node,
            messageId: "bp",
            data: { value: "@media (width)" },
          });
        }
      }),
  ),

  "named-container-query": rule(
    "Every container query names its container: /vp or /x-<slug> (CC-56).",
    {
      unnamed:
        "Container query `{{value}}` has no container name. Write it as `...:/vp` or `.../x-<slug>:` (CC-56).",
    },
    (context) =>
      onStrings((text, node) => {
        for (const t of tokensOf(text)) {
          if (t.utility === "@container")
            context.report({
              node,
              messageId: "unnamed",
              data: { value: t.raw },
            });
          const bad = t.variants.find(
            (v) => v.startsWith("@") && !v.includes("/"),
          );
          if (bad)
            context.report({
              node,
              messageId: "unnamed",
              data: { value: t.raw },
            });
        }
      }),
  ),

  "space-scale": rule(
    "Spacing utilities only from the scale: 0-6, 8, 10, 12, 16 (G-18).",
    {
      off: "`{{value}}` is off the spacing scale (0-6, 8, 10, 12, 16) (G-18).",
    },
    (context) =>
      onStrings((text, node) => {
        for (const t of tokensOf(text)) {
          const m = SPACE_NUM.exec(t.utility);
          if (
            (m && !SPACE_STEPS.has(m[2] ?? "")) ||
            SPACE_ARBITRARY.test(t.utility)
          ) {
            context.report({ node, messageId: "off", data: { value: t.raw } });
          }
        }
      }),
  ),

  "no-transform-layout": rule(
    "No transform on an element that carries layout or a state mark (G-87). Partial check: centering by translate and inline `transform`.",
    {
      t: "Do not lay out or center with transform (`{{value}}`); use flex, grid or inset (G-87).",
    },
    (context) => ({
      ...onStrings((text, node) => {
        const toks = tokensOf(text);
        const centered = toks.some((t) =>
          /^(top|left|inset)-(1\/2|full)$/.test(t.utility),
        );
        for (const t of toks) {
          if (
            /^-?translate-[xy]?-?.+$/.test(t.utility) &&
            (centered || /1\/2|full/.test(t.utility))
          ) {
            context.report({ node, messageId: "t", data: { value: t.raw } });
          }
        }
      }),
      Property(node) {
        const key = node.key.name ?? node.key.value;
        if (key === "transform")
          context.report({
            node,
            messageId: "t",
            data: { value: "style transform" },
          });
      },
    }),
  ),

  "no-secret-announce": rule(
    "No announcement argument derived from a secret field (LVR-08).",
    {
      secret:
        "`{{name}}` looks like secret material and must not reach a live-region announcement (LVR-08).",
    },
    (context) => {
      const announcers = new Set(["announce"]);
      const secretIn = (node) => {
        if (!node || typeof node !== "object") return null;
        if (node.type === "Identifier" && SECRET_NAME.test(node.name))
          return node.name;
        if (
          node.type === "MemberExpression" &&
          node.property.type === "Identifier" &&
          SECRET_NAME.test(node.property.name)
        ) {
          return node.property.name;
        }
        for (const key of Object.keys(node)) {
          if (key === "parent" || key === "loc" || key === "range") continue;
          const child = node[key];
          for (const c of Array.isArray(child) ? child : [child]) {
            const found = c && typeof c.type === "string" ? secretIn(c) : null;
            if (found) return found;
          }
        }
        return null;
      };
      return {
        VariableDeclarator(node) {
          if (
            node.id.type === "Identifier" &&
            node.init?.type === "CallExpression" &&
            node.init.callee.name === "useAnnounce"
          ) {
            announcers.add(node.id.name);
          }
        },
        CallExpression(node) {
          const callee = node.callee;
          const name =
            callee.type === "Identifier"
              ? callee.name
              : callee.type === "MemberExpression"
                ? callee.property.name
                : null;
          if (!name || !announcers.has(name)) return;
          for (const arg of node.arguments) {
            const found = secretIn(arg);
            if (found)
              context.report({
                node: arg,
                messageId: "secret",
                data: { name: found },
              });
          }
        },
      };
    },
  ),

  "no-em-dash": rule(
    "No em dashes anywhere in source (G-47).",
    { em: "Em dash. Use a comma, colon, parentheses or two sentences (G-47)." },
    (context) => ({
      Program() {
        const text = context.sourceCode.getText();
        for (
          let i = text.indexOf("\u2014");
          i !== -1;
          i = text.indexOf("\u2014", i + 1)
        ) {
          context.report({
            loc: context.sourceCode.getLocFromIndex(i),
            messageId: "em",
          });
        }
      },
    }),
  ),

  "no-jsx-literal": rule(
    "No user-visible string literal in JSX: props, children or the messages object (CC-35).",
    {
      lit: "Visible string `{{value}}` in JSX. Take it from a prop, children or the component's messages object (CC-35).",
    },
    (context) => ({
      JSXText(node) {
        if (/[A-Za-z]/.test(node.value))
          context.report({
            node,
            messageId: "lit",
            data: { value: node.value.trim() },
          });
      },
      JSXAttribute(node) {
        const name = node.name.type === "JSXIdentifier" ? node.name.name : "";
        if (
          ["aria-label", "title", "alt", "placeholder"].includes(name) &&
          node.value?.type === "Literal" &&
          /[A-Za-z]/.test(String(node.value.value))
        ) {
          context.report({
            node,
            messageId: "lit",
            data: { value: String(node.value.value) },
          });
        }
      },
    }),
  ),

  "icon-size": rule(
    "Icon sizes come from the G-35 set (ICN-01).",
    {
      size: "`<{{el}} size={{{n}}}>` is not an allowed size for it ({{allowed}}) (ICN-01).",
    },
    (context) => ({
      JSXOpeningElement(node) {
        const el = node.name.type === "JSXIdentifier" ? node.name.name : "";
        if (!ICON_COMPONENTS.has(el)) return;
        for (const attr of node.attributes) {
          if (attr.type !== "JSXAttribute" || attr.name.name !== "size")
            continue;
          const v =
            attr.value?.type === "JSXExpressionContainer"
              ? attr.value.expression
              : attr.value;
          if (
            v?.type === "Literal" &&
            typeof v.value === "number" &&
            !ICON_SIZES[el].includes(v.value)
          ) {
            context.report({
              node: attr,
              messageId: "size",
              data: { el, n: v.value, allowed: ICON_SIZES[el].join(", ") },
            });
          }
        }
      },
    }),
  ),

  "no-icon-color": rule(
    "An icon takes its color from the parent: no color, fill, stroke or opacity (ICN-03).",
    {
      color:
        "Do not color an icon (`{{value}}`); set the color on its parent (ICN-03).",
    },
    (context) => ({
      JSXOpeningElement(node) {
        const el = node.name.type === "JSXIdentifier" ? node.name.name : "";
        if (!ICON_COMPONENTS.has(el)) return;
        for (const attr of node.attributes) {
          if (attr.type !== "JSXAttribute") continue;
          const name = attr.name.name;
          if (
            ["color", "fill", "stroke", "strokeWidth", "opacity"].includes(name)
          ) {
            context.report({
              node: attr,
              messageId: "color",
              data: { value: name },
            });
          }
          if (name === "className") {
            const strings = [];
            const collect = (n) => {
              if (!n || typeof n !== "object") return;
              if (n.type === "Literal" && typeof n.value === "string")
                strings.push(n.value);
              if (n.type === "TemplateElement")
                strings.push(n.value.cooked ?? "");
              for (const k of Object.keys(n))
                if (k !== "parent" && k !== "loc" && k !== "range") {
                  const c = n[k];
                  (Array.isArray(c) ? c : [c]).forEach(
                    (x) => x && typeof x.type === "string" && collect(x),
                  );
                }
            };
            collect(attr.value);
            for (const s of strings) {
              const bad = tokensOf(s).find(
                (t) =>
                  /^(text|fill|stroke|opacity|bg|border)-/.test(t.utility) &&
                  !/^(text-(left|right|center|start|end)|border-(0|[xytblrse]-?\d*))$/.test(
                    t.utility,
                  ),
              );
              if (bad)
                context.report({
                  node: attr,
                  messageId: "color",
                  data: { value: bad.raw },
                });
            }
          }
        }
      },
    }),
  ),

  "sticky-allowlist": rule(
    "sticky and fixed positioning only inside the allowed components (STK-03).",
    {
      pos: "`{{value}}` positions an element outside the allowed components. Only sticky-regions (and the overlay surfaces: dialog, drawer, overlay-stack, live-region; and the pagination, wizard and anchor-nav sticky parts) may use sticky or fixed (STK-03, STK-04).",
    },
    (context) => {
      if (
        /\/components\/(sticky-regions|dialog|drawer|overlay-stack|live-region|anchor-nav|pagination|wizard)\//.test(
          fileOf(context),
        )
      )
        return {};
      return onStrings((text, node) => {
        for (const t of tokensOf(text)) {
          if (t.utility === "sticky" || t.utility === "fixed")
            context.report({
              node,
              messageId: "pos",
              data: { value: t.raw },
            });
        }
        const decl = /position\s*:\s*(sticky|fixed)\b/.exec(text);
        if (decl)
          context.report({
            node,
            messageId: "pos",
            data: { value: decl[0] },
          });
      });
    },
  ),

  "no-vh": rule(
    "Height sizes use dvh or svh, never vh, lvh or h-screen (STK-09, G-80).",
    {
      vh: "`{{value}}` uses vh or lvh. Use dvh or svh (STK-09, G-80).",
    },
    (context) =>
      onStrings((text, node) => {
        const unit = /\d(?:\.\d+)?l?vh(?![a-z])/i.exec(text);
        if (unit)
          context.report({ node, messageId: "vh", data: { value: unit[0] } });
        for (const t of tokensOf(text)) {
          if (/^(min-|max-)?h-(screen|lvh)$/.test(t.utility))
            context.report({ node, messageId: "vh", data: { value: t.raw } });
        }
      }),
  ),

  "icon-registry": rule(
    "lucide-react and simple-icons are imported only by the icon registry (ICN-11).",
    {
      where: "Import `{{source}}` only in {{allowed}} (ICN-11).",
      star: "No wildcard import of `{{source}}`: named imports only (ICN-11).",
    },
    (context) => ({
      ImportDeclaration(node) {
        const source = String(node.source.value);
        const allowed = source.startsWith("lucide-react")
          ? "src/components/icon/registry.ts"
          : source.startsWith("simple-icons")
            ? "src/components/icon/ecosystems.ts"
            : null;
        if (!allowed) return;
        if (
          node.specifiers.some((s) => s.type === "ImportNamespaceSpecifier")
        ) {
          context.report({ node, messageId: "star", data: { source } });
        }
        if (!fileOf(context).endsWith(allowed))
          context.report({
            node,
            messageId: "where",
            data: { source, allowed },
          });
      },
    }),
  ),

  "ecosystem-glyph-scope": rule(
    "EcosystemGlyph is internal to ecosystem-tile (ICN-08).",
    {
      scope:
        "EcosystemGlyph is @internal: only `ecosystem-tile` may import it; use EcosystemTile (ICN-08).",
    },
    (context) => ({
      ImportSpecifier(node) {
        if (node.imported.name !== "EcosystemGlyph") return;
        const file = fileOf(context);
        if (/\/components\/(ecosystem-tile|icon)\//.test(file)) return;
        context.report({ node, messageId: "scope" });
      },
    }),
  ),

  "verdict-glyph-scope": rule(
    "Verdict glyphs are reserved to verdict components (ICN-07, G-37).",
    {
      scope:
        "VerdictIcon is reserved to verdict-pill, stat-tile, count-badge, tree-view, timeline and command-palette; never reuse it as a generic mark (ICN-07).",
    },
    (context) => ({
      ImportSpecifier(node) {
        if (node.imported.name !== "VerdictIcon") return;
        if (
          /\/components\/(verdict-pill|stat-tile|count-badge|tree-view|timeline|command-palette|icon)\//.test(
            fileOf(context),
          )
        )
          return;
        context.report({ node, messageId: "scope" });
      },
    }),
  ),
  "no-container-fixed": rule(
    "A file that declares a container never positions anything fixed inside it (CC-61).",
    {
      fixed:
        "`{{value}}` in a file that declares a container: container-type makes the container the containing block for fixed descendants. Render fixed and layered elements in the overlay root (CC-61).",
    },
    (context) => {
      // The overlay root is the sanctioned owner of fixed layers (CC-61).
      if (/\/components\/overlay-stack\//.test(fileOf(context))) return {};
      const containers = [];
      const fixed = [];
      return {
        ...onStrings((text, node) => {
          for (const t of tokensOf(text)) {
            if (/^@container(\/|$)/.test(t.utility)) containers.push(node);
            if (t.utility === "fixed") fixed.push({ node, value: t.raw });
          }
          if (/container-type\s*:/.test(text)) containers.push(node);
          const decl = /position\s*:\s*fixed\b/.exec(text);
          if (decl) fixed.push({ node, value: decl[0] });
        }),
        Property(node) {
          const key = node.key.name ?? node.key.value;
          if (key === "containerType") containers.push(node);
        },
        "Program:exit"() {
          if (containers.length === 0) return;
          for (const f of fixed)
            context.report({
              node: f.node,
              messageId: "fixed",
              data: { value: f.value },
            });
        },
      };
    },
  ),

  "no-literal-shortcut": rule(
    "A keyboard chord is never typed as literal keys; it comes from the shortcut registry (KBD-03).",
    {
      chord:
        "`{{value}}` looks like a keyboard chord typed as literal keys. Pass a registry id to Kbd (KBD-03).",
    },
    (context) => {
      const CHORD =
        /(?:^|\s)(?:[\u2318\u2303\u2325\u21e7]\s*[A-Za-z0-9/?]|(?:Ctrl|Control|Cmd|Command|Meta|Alt|Option|Shift)\s*\+\s*\S)/;
      const check = (text, node) => {
        const hit = CHORD.exec(text);
        if (hit)
          context.report({
            node,
            messageId: "chord",
            data: { value: text.trim() },
          });
      };
      return {
        JSXText(node) {
          check(node.value, node);
        },
        JSXAttribute(node) {
          if (
            node.value?.type === "Literal" &&
            typeof node.value.value === "string"
          )
            check(node.value.value, node);
        },
        JSXExpressionContainer(node) {
          if (
            node.expression.type === "Literal" &&
            typeof node.expression.value === "string"
          )
            check(node.expression.value, node);
        },
      };
    },
  ),

  "field-label": rule(
    "A field label is a noun in sentence case, at most 40 characters, with no trailing colon (FLD-09).",
    {
      long: "Field label `{{value}}` is longer than 40 characters (FLD-09).",
      colon:
        "Field label `{{value}}` ends with a colon; the layout supplies the separation (FLD-09).",
      title:
        "Field label `{{value}}` is in title case; write sentence case (FLD-09).",
    },
    (context) => ({
      JSXElement(node) {
        const open = node.openingElement.name;
        if (open.type !== "JSXIdentifier" || open.name !== "FieldLabel") return;
        const parts = node.children.filter((c) => c.type === "JSXText");
        if (
          parts.length === 0 ||
          node.children.some((c) => c.type !== "JSXText")
        )
          return;
        const text = parts
          .map((c) => c.value)
          .join("")
          .replace(/\s+/g, " ")
          .trim();
        if (!text) return;
        const data = { value: text };
        if (text.length > 40) context.report({ node, messageId: "long", data });
        if (/:$/.test(text)) context.report({ node, messageId: "colon", data });
        const capped = text
          .split(" ")
          .slice(1)
          .filter((w) => /^[A-Z][a-z]/.test(w));
        if (capped.length >= 2)
          context.report({ node, messageId: "title", data });
      },
    }),
  ),

  "no-secret-textarea": rule(
    "A Textarea or TextareaControl must not hold a secret; use secret-input (TXA-06).",
    {
      secret:
        "`{{name}}` looks like secret material: a Textarea must not hold a secret. Use secret-input (TXA-06).",
    },
    (context) => ({
      JSXOpeningElement(node) {
        const el = node.name.type === "JSXIdentifier" ? node.name.name : "";
        if (el !== "Textarea" && el !== "TextareaControl") return;
        for (const attr of node.attributes) {
          if (
            attr.type !== "JSXAttribute" ||
            !["name", "id"].includes(attr.name.name)
          )
            continue;
          const v =
            attr.value?.type === "JSXExpressionContainer"
              ? attr.value.expression
              : attr.value;
          if (
            v?.type === "Literal" &&
            typeof v.value === "string" &&
            /(secret|token|password|passwd|api[-_]?key|credential)/i.test(
              v.value,
            )
          )
            context.report({
              node: attr,
              messageId: "secret",
              data: { name: v.value },
            });
        }
      },
    }),
  ),
};

export default { meta: { name: "eslint-plugin-kurra" }, rules };
