// ESLint rules named by the form-modes contract (section 12, P10). Source only: they are not registered in
// `eslint-rules/index.js` (shared file, see the handoff notes). Each takes the `(description, messages, create)` shape used there.
const rule = (description, messages, create) => ({
  meta: { type: "problem", docs: { description }, messages, schema: [] },
  create,
});

const jsxName = (n) =>
  n.type === "JSXIdentifier"
    ? n.name
    : n.type === "JSXMemberExpression"
      ? `${jsxName(n.object)}.${n.property.name}`
      : "";

const DIALOG_MAX_FIELDS = 5;
const WIZARD_MIN_STEPS = 3;
const WIZARD_MAX_STEPS = 5;

function* descendants(node) {
  for (const child of node.children ?? []) {
    if (child.type === "JSXElement") {
      yield child;
      yield* descendants(child);
    } else if (child.type === "JSXExpressionContainer") {
      yield* walkExpr(child.expression);
    } else if (child.type === "JSXFragment") {
      yield* descendants(child);
    }
  }
}

function* walkExpr(e) {
  if (!e || typeof e !== "object") return;
  if (e.type === "JSXElement") {
    yield e;
    yield* descendants(e);
    return;
  }
  if (e.type === "JSXFragment") {
    yield* descendants(e);
    return;
  }
  for (const key of Object.keys(e)) {
    if (key === "parent" || key === "loc" || key === "range") continue;
    const v = e[key];
    if (Array.isArray(v)) for (const x of v) yield* walkExpr(x);
    else if (v && typeof v.type === "string") yield* walkExpr(v);
  }
}

export const formModesRules = {
  "dialog-field-limit": rule(
    "A Dialog holds 2 to 5 fields, never more (FMD-01, DLG-11).",
    {
      many: "A dialog holds at most {{max}} fields, this one has {{count}}. Move the form to a page or a Drawer (FMD-01).",
    },
    (context) => ({
      JSXElement(node) {
        if (jsxName(node.openingElement.name) !== "DialogContent") return;
        let count = 0;
        for (const el of descendants(node))
          if (jsxName(el.openingElement.name) === "Field") count += 1;
        if (count > DIALOG_MAX_FIELDS)
          context.report({
            node,
            messageId: "many",
            data: { max: String(DIALOG_MAX_FIELDS), count: String(count) },
          });
      },
    }),
  ),

  "wizard-step-limit": rule(
    "A Wizard has 3 to 5 named steps (FMD-04).",
    {
      count:
        "A wizard has {{min}} to {{max}} steps, this one has {{count}} (FMD-04, FMD-05).",
      name: "Every wizard step needs a `label` (FMD-04).",
    },
    (context) => ({
      JSXOpeningElement(node) {
        if (jsxName(node.name) !== "Wizard") return;
        const attr = node.attributes.find(
          (a) => a.type === "JSXAttribute" && a.name.name === "steps",
        );
        const arr = attr?.value?.expression;
        if (arr?.type !== "ArrayExpression") return;
        const count = arr.elements.length;
        if (count < WIZARD_MIN_STEPS || count > WIZARD_MAX_STEPS)
          context.report({
            node: attr,
            messageId: "count",
            data: {
              min: String(WIZARD_MIN_STEPS),
              max: String(WIZARD_MAX_STEPS),
              count: String(count),
            },
          });
        for (const step of arr.elements)
          if (
            step?.type === "ObjectExpression" &&
            !step.properties.some(
              (p) => p.type === "Property" && p.key.name === "label",
            )
          )
            context.report({ node: step, messageId: "name" });
      },
    }),
  ),

  "no-dialog-in-dialog": rule(
    "A dialog never opens another dialog; swap the body inline instead (FMD-03, G-25).",
    {
      nested:
        "`{{name}}` inside a `DialogContent`: no dialog from a dialog. Swap the body inline (FMD-03, G-25).",
    },
    (context) => ({
      JSXElement(node) {
        if (jsxName(node.openingElement.name) !== "DialogContent") return;
        for (const el of descendants(node)) {
          const name = jsxName(el.openingElement.name);
          if (name === "Dialog" || name === "ConfirmDialog")
            context.report({ node: el, messageId: "nested", data: { name } });
        }
      },
    }),
  ),
};
