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

const STICKY_OWNERS =
  /\/components\/(sticky-regions|dialog|drawer|overlay-stack|live-region|anchor-nav|pagination|wizard|bulk-bar|form-layout|toast|floating-actions|shell)\//;

// FAB-01, FAB-03, STK-03: fixed and sticky positioning only in the components that own a pinned surface.
// ---- JSX helpers for the component-composition rules ----
const jsxName = (n) => {
  if (!n) return "";
  if (n.type === "JSXIdentifier") return n.name;
  if (n.type === "JSXMemberExpression")
    return `${jsxName(n.object)}.${n.property.name}`;
  return "";
};
const attrOf = (open, name) =>
  open.attributes.find(
    (a) => a.type === "JSXAttribute" && a.name.name === name,
  );
/** The literal string value of an attribute, or null when it is absent or computed. */
const attrString = (open, name) => {
  const a = attrOf(open, name);
  if (!a?.value) return null;
  const v =
    a.value.type === "JSXExpressionContainer" ? a.value.expression : a.value;
  if (v.type === "Literal" && typeof v.value === "string") return v.value;
  if (v.type === "TemplateLiteral" && v.expressions.length === 0)
    return v.quasis[0].value.cooked;
  return null;
};
/** Every string literal and template chunk under a node (a className built with cn(...)). */
const stringsIn = (node, out = []) => {
  if (!node || typeof node !== "object") return out;
  if (node.type === "Literal" && typeof node.value === "string")
    out.push(node.value);
  else if (node.type === "TemplateElement" && node.value.cooked)
    out.push(node.value.cooked);
  for (const [k, v] of Object.entries(node)) {
    if (k === "parent") continue;
    if (Array.isArray(v)) v.forEach((c) => stringsIn(c, out));
    else if (v && typeof v === "object" && v.type) stringsIn(v, out);
  }
  return out;
};
const classTokens = (open) => {
  const a = attrOf(open, "className");
  return a?.value ? tokensOf(stringsIn(a.value).join(" ")) : [];
};
const jsxAncestors = (node) => {
  const list = [];
  for (let p = node.parent; p; p = p.parent)
    if (p.type === "JSXElement") list.push(p);
  return list;
};
const ELEMENT_NAMES = (el) => {
  const open = el.openingElement;
  return { name: jsxName(open.name), open };
};
/**
 * Highest count of matching elements one render can show under `node`: the two arms of a conditional are alternatives,
 * a `.map` callback and other calls are not walked.
 */
const countJsx = (node, match) => {
  if (!node) return 0;
  switch (node.type) {
    case "JSXElement":
      return (
        (match(node) ? 1 : 0) +
        node.children.reduce((n, c) => n + countJsx(c, match), 0)
      );
    case "JSXFragment":
      return node.children.reduce((n, c) => n + countJsx(c, match), 0);
    case "JSXExpressionContainer":
      return countJsx(node.expression, match);
    case "ConditionalExpression":
      return Math.max(
        countJsx(node.consequent, match),
        countJsx(node.alternate, match),
      );
    case "LogicalExpression":
      return countJsx(node.left, match) + countJsx(node.right, match);
    case "ParenthesizedExpression":
      return countJsx(node.expression, match);
    default:
      return 0;
  }
};

const noFixedPosition = rule(
  "fixed and sticky positioning only inside the allowed components (STK-03, FAB-01).",
  {
    pos: "`{{value}}` positions an element outside the allowed components. Only sticky-regions, bulk-bar, form-layout, toast, overlay-stack (and the overlay surfaces: dialog, drawer, live-region; and the pagination, wizard and anchor-nav sticky parts) may use sticky or fixed (STK-03, FAB-01).",
  },
  (context) => {
    if (STICKY_OWNERS.test(fileOf(context))) return {};
    return onStrings((text, node) => {
      for (const t of tokensOf(text)) {
        if (t.utility === "sticky" || t.utility === "fixed")
          context.report({ node, messageId: "pos", data: { value: t.raw } });
      }
      const decl = /position\s*:\s*(sticky|fixed)\b/.exec(text);
      if (decl)
        context.report({ node, messageId: "pos", data: { value: decl[0] } });
    });
  },
);

const noVh = rule(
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
);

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

  "no-fixed-position": noFixedPosition,
  // Earlier name of the same rule (STK-03), kept so existing directives and docs still resolve.
  "sticky-allowlist": noFixedPosition,

  "no-vh": noVh,
  // The name the floating-actions contract uses (FAB-05); same check.
  "no-100vh": noVh,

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
  "primary-in-header": rule(
    "A primary Button is never a floating launcher: it belongs to the page header, a dialog footer or a form footer (FAB-03).",
    {
      floating:
        "A primary Button inside a positioned element with bottom-* or right-* and a pill or size-* class is a floating launcher. The primary action lives in the page header, dialog footer or form footer (FAB-03).",
    },
    (context) => ({
      JSXElement(node) {
        const { name, open } = ELEMENT_NAMES(node);
        if (name !== "Button" || attrString(open, "variant") !== "primary")
          return;
        const own = classTokens(open);
        const isShape = (t) =>
          t.utility === "rounded-pill" || /^size-/.test(t.utility);
        for (const el of [node, ...jsxAncestors(node)]) {
          const tokens = classTokens(el.openingElement);
          const positioned = tokens.some((t) =>
            ["fixed", "absolute", "sticky"].includes(t.utility),
          );
          const edge = tokens.some((t) => /^(bottom|right)-/.test(t.utility));
          const shape = tokens.some(isShape) || own.some(isShape);
          if (positioned && edge && shape) {
            context.report({ node, messageId: "floating" });
            return;
          }
        }
      },
    }),
  ),

  "no-nested-copy": rule(
    "CopyControl is a sibling of its value, never inside a link, button, tab, menu item, option, tooltip, toast or popover trigger (CPY-13).",
    {
      nested:
        "CopyControl inside {{host}}: an interactive control cannot nest another one. Render it as a sibling of its value (CPY-13).",
    },
    (context) => {
      const HOSTS = new Set([
        "a",
        "button",
        "Link",
        "Button",
        "IconButton",
        "ToggleButton",
        "SplitButton",
        "Tab",
        "TabsTrigger",
        "DropdownMenuItem",
        "DropdownMenuCheckboxItem",
        "DropdownMenuRadioItem",
        "DropdownMenuSubTrigger",
        "ComboboxItem",
        "SelectItem",
        "Tooltip",
        "TooltipContent",
        "Toast",
        "PopoverTrigger",
      ]);
      const ROLES = new Set([
        "link",
        "button",
        "tab",
        "menuitem",
        "option",
        "tooltip",
        "alert",
      ]);
      return {
        JSXElement(node) {
          if (jsxName(node.openingElement.name) !== "CopyControl") return;
          for (const el of jsxAncestors(node)) {
            const name = jsxName(el.openingElement.name);
            const role = attrString(el.openingElement, "role");
            const host = HOSTS.has(name)
              ? name
              : ROLES.has(role)
                ? `role="${role}"`
                : null;
            if (host) {
              context.report({ node, messageId: "nested", data: { host } });
              return;
            }
          }
        },
      };
    },
  ),

  "no-secret-copy": rule(
    "A secret CopyControl is mounted only inside SecretCopyScope, and never inside a masked (data-secret) view (CPY-07).",
    {
      scope:
        "CopyControl with `secret` outside SecretCopyScope: a secret is copied only from the creation dialog's scope (CPY-07).",
      masked:
        "CopyControl inside a masked `data-secret` view: a masked secret is never copyable; use SecretCopyScope where it is shown once (CPY-07).",
    },
    (context) => ({
      JSXElement(node) {
        const open = node.openingElement;
        if (jsxName(open.name) !== "CopyControl") return;
        const ancestors = jsxAncestors(node);
        const scoped = ancestors.some(
          (el) => jsxName(el.openingElement.name) === "SecretCopyScope",
        );
        const secretProp = attrOf(open, "secret");
        const secret =
          secretProp &&
          !(
            secretProp.value?.type === "JSXExpressionContainer" &&
            secretProp.value.expression.type === "Literal" &&
            secretProp.value.expression.value === false
          );
        if (secret && !scoped) {
          context.report({ node, messageId: "scope" });
          return;
        }
        if (
          !scoped &&
          ancestors.some((el) => attrOf(el.openingElement, "data-secret"))
        )
          context.report({ node, messageId: "masked" });
      },
    }),
  ),

  "solid-danger-confirm-only": rule(
    "The solid danger fill is applied by confirm-dialog only (CFM-04, BTN-02).",
    {
      solid:
        "`{{value}}` is the solid danger treatment, reserved to confirm-dialog (and the Button variant it selects). Use a `danger` outline Button elsewhere (CFM-04, BTN-02).",
    },
    (context) => {
      if (/\/components\/(confirm-dialog|button)\//.test(fileOf(context)))
        return {};
      return {
        ...onStrings((text, node) => {
          for (const t of tokensOf(text)) {
            if (/^bg-danger-solid(-hover)?$/.test(t.utility))
              context.report({
                node,
                messageId: "solid",
                data: { value: t.raw },
              });
          }
        }),
        JSXAttribute(node) {
          if (
            node.name.name === "variant" &&
            node.value?.type === "Literal" &&
            node.value.value === "danger-solid"
          )
            context.report({
              node,
              messageId: "solid",
              data: { value: 'variant="danger-solid"' },
            });
        },
      };
    },
  ),

  "no-split-in-footer": rule(
    "A SplitButton is never in a dialog or drawer footer: a footer is Cancel plus one primary (SPB-06).",
    {
      footer:
        "SplitButton inside {{host}}: a footer is Cancel plus one primary, so a split button does not belong there (SPB-06).",
    },
    (context) => ({
      JSXElement(node) {
        if (jsxName(node.openingElement.name) !== "SplitButton") return;
        for (const el of jsxAncestors(node)) {
          const name = jsxName(el.openingElement.name);
          const slot = attrString(el.openingElement, "data-slot");
          const host = /^(Dialog|Drawer|AlertDialog|ConfirmDialog)Footer$/.test(
            name,
          )
            ? name
            : /^(dialog|drawer)-footer$/.test(slot ?? "")
              ? `data-slot="${slot}"`
              : null;
          if (host) {
            context.report({ node, messageId: "footer", data: { host } });
            return;
          }
        }
      },
    }),
  ),

  "one-split-per-view": rule(
    "At most one SplitButton in one rendered view (SPB-08). Checked inside one JSX tree; across files the dev warning counts.",
    {
      many: "A second SplitButton in the same view (SPB-08): the view has one split, the rest are plain buttons or a menu.",
    },
    (context) => {
      const isSplit = (el) => jsxName(el.openingElement.name) === "SplitButton";
      const seen = new WeakSet();
      return {
        JSXElement(node) {
          // Judge each tree once, from its outermost element.
          if (jsxAncestors(node).length > 0 || seen.has(node)) return;
          seen.add(node);
          const all = [];
          const collect = (n) => {
            if (!n || typeof n !== "object") return;
            if (n.type === "JSXElement" && isSplit(n)) all.push(n);
            for (const [k, v] of Object.entries(n)) {
              if (k === "parent") continue;
              if (Array.isArray(v)) v.forEach(collect);
              else if (v && typeof v === "object" && v.type) collect(v);
            }
          };
          collect(node);
          if (all.length > 1 && countJsx(node, isSplit) > 1)
            context.report({ node: all[1], messageId: "many" });
        },
      };
    },
  ),

  "no-nested-table": rule(
    "No table inside a table or a Card (G-74, TBL-16).",
    {
      nested:
        "`{{name}}` inside {{host}}: a table is never nested in a table or a Card. Use a description list or a flat list (G-74, TBL-16).",
    },
    (context) => {
      const TABLES = new Set(["Table", "table"]);
      const HOSTS = new Set([
        "Table",
        "table",
        "Card",
        "CardBody",
        "CardContent",
      ]);
      return {
        JSXElement(node) {
          const name = jsxName(node.openingElement.name);
          if (!TABLES.has(name)) return;
          for (const el of jsxAncestors(node)) {
            const host = jsxName(el.openingElement.name);
            if (HOSTS.has(host)) {
              context.report({
                node,
                messageId: "nested",
                data: { name, host },
              });
              return;
            }
          }
        },
      };
    },
  ),

  "icon-meaning": rule(
    "One glyph carries one meaning: the copy glyph is Copy, the trash glyph is Delete or Revoke, the pencil is Edit (ICB-06).",
    {
      glyph:
        'IconButton "{{label}}" draws the `{{glyph}}` glyph, which means {{meaning}} (ICB-06).',
      label:
        'IconButton "{{label}}" is a {{verb}} action: draw the `{{glyph}}` glyph, not `{{used}}` (ICB-06).',
    },
    (context) => {
      const BY_GLYPH = {
        copy: [/^(copy)\b/i, "Copy"],
        delete: [/^(delete|revoke)\b/i, "Delete or Revoke"],
        edit: [/^(edit|rename)\b/i, "Edit"],
      };
      const BY_VERB = [
        [/^copy\b/i, "copy", "Copy"],
        [/^(delete|revoke)\b/i, "delete", "Delete or Revoke"],
        [/^(edit|rename)\b/i, "edit", "Edit"],
      ];
      return {
        JSXElement(node) {
          if (jsxName(node.openingElement.name) !== "IconButton") return;
          const label = attrString(node.openingElement, "aria-label");
          if (!label) return;
          const glyphEl = node.children.find(
            (c) =>
              c.type === "JSXElement" &&
              jsxName(c.openingElement.name) === "Icon",
          );
          const glyph = glyphEl
            ? attrString(glyphEl.openingElement, "name")
            : null;
          if (!glyph) return;
          const own = BY_GLYPH[glyph];
          if (own && !own[0].test(label))
            context.report({
              node,
              messageId: "glyph",
              data: { label, glyph, meaning: own[1] },
            });
          for (const [re, want, verb] of BY_VERB) {
            if (re.test(label) && glyph !== want)
              context.report({
                node,
                messageId: "label",
                data: { label, verb, glyph: want, used: glyph },
              });
          }
        },
      };
    },
  ),

  "danger-last": rule(
    "A destructive IconButton is last in its group, never beside Copy or Edit (ICB-09).",
    {
      last: "A danger IconButton is followed by another IconButton: put the destructive one last so it is not adjacent to Copy or Edit (ICB-09).",
    },
    (context) => ({
      JSXElement(node) {
        const kids = node.children.filter((c) => c.type === "JSXElement");
        const isIcon = (c) => jsxName(c.openingElement.name) === "IconButton";
        kids.forEach((c, i) => {
          if (
            isIcon(c) &&
            attrString(c.openingElement, "variant") === "danger" &&
            kids.slice(i + 1).some(isIcon)
          )
            context.report({ node: c, messageId: "last" });
        });
      },
    }),
  ),

  "no-hover-only": rule(
    "An action revealed on hover is also revealed on focus-within and on a coarse pointer (ICB-04, G-22).",
    {
      hover:
        "`{{value}}` hides an element until hover. Add a focus-within reveal and a `pointer-coarse:opacity-100` (or keep it visible) so keyboard and touch users reach it (ICB-04, G-22).",
    },
    (context) => {
      const check = (text, node) => {
        const tokens = tokensOf(text);
        const hidden = tokens.find(
          (t) =>
            t.variants.length === 0 &&
            (t.utility === "opacity-0" || t.utility === "invisible"),
        );
        if (!hidden) return;
        const reveals = (re) =>
          tokens.some(
            (t) =>
              re.test(t.variants.join(":")) &&
              /^(opacity-(100|full)|visible)$/.test(t.utility),
          );
        if (!reveals(/(^|:|-)hover$|group-hover|peer-hover/)) return;
        const focus = reveals(/focus-within|focus-visible|(^|:)focus$/);
        const coarse = reveals(/pointer-coarse|hover-none/);
        if (!focus || !coarse)
          context.report({
            node,
            messageId: "hover",
            data: { value: text.trim().slice(0, 80) },
          });
      };
      // An array of class strings is joined (`[...].join(" ")`), so judge it whole.
      const classArray = (n) =>
        n?.type === "ArrayExpression" &&
        n.elements.length > 0 &&
        n.elements.every(
          (e) => e?.type === "Literal" && typeof e.value === "string",
        );
      return {
        ...onStrings((text, node) => {
          if (classArray(node.parent)) return;
          check(text, node);
        }),
        ArrayExpression(node) {
          if (classArray(node))
            check(node.elements.map((e) => e.value).join(" "), node);
        },
      };
    },
  ),

  "no-verdict-token-in-control": rule(
    "A pressed or selected control uses brand tokens, never verdict tokens (TGB-04, G-10).",
    {
      verdict:
        "`{{value}}` uses a verdict token in a control. Pressed and selected states are brand; verdict colors are for verdicts (TGB-04, G-10).",
    },
    (context) => {
      if (
        !/\/components\/(toggle-button|segmented-control|lens-switcher)\/[^/]+$/.test(
          fileOf(context),
        ) ||
        /\.(test|states)\.tsx?$/.test(fileOf(context))
      )
        return {};
      return {
        ...onStrings((text, node) => {
          for (const t of tokensOf(text)) {
            if (/verdict/.test(t.utility))
              context.report({
                node,
                messageId: "verdict",
                data: { value: t.raw },
              });
          }
        }),
        JSXAttribute(node) {
          if (node.name.name === "data-verdict")
            context.report({
              node,
              messageId: "verdict",
              data: { value: "data-verdict" },
            });
        },
      };
    },
  ),

  "one-verdict-pill-per-row": rule(
    "One VerdictPill per row, list item or card (VDP-03).",
    {
      many: "Two VerdictPill in one {{host}}: a row carries one verdict; the second is a plain chip, count or text (VDP-03).",
    },
    (context) => {
      const isPill = (el) => jsxName(el.openingElement.name) === "VerdictPill";
      const HOSTS = new Set(["li", "article", "tr", "TableRow", "ListItem"]);
      return {
        JSXElement(node) {
          const name = jsxName(node.openingElement.name);
          const role = attrString(node.openingElement, "role");
          if (!HOSTS.has(name) && role !== "row") return;
          if (countJsx(node, isPill) > 1)
            context.report({
              node,
              messageId: "many",
              data: { host: role === "row" ? 'role="row"' : name },
            });
        },
      };
    },
  ),
};

export default { meta: { name: "eslint-plugin-kurra" }, rules };
