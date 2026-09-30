/** Where a form lives (FMD-01). Rules only: nothing here renders. */
export type FormMode = "inline" | "dialog" | "drawer" | "page" | "wizard";

export type FormModeInput = {
  /** Visible editable fields. A radio or checkbox group counts as one field. */
  fieldCount: number;
  /** Reversible, single line value (default true). */
  reversible?: boolean;
  /** Cross-field validation or later fields depending on earlier answers. */
  hasDependencies?: boolean;
  hasSecret?: boolean;
  /** The list must stay visible while editing. */
  needsListContext?: boolean;
  /** Reachable, shareable or bookmarked (G section 3.1). */
  reachableByUrl?: boolean;
  /** The form scrolls (long). */
  scrolls?: boolean;
  /** Steps, when the flow is stepped. `dependent` means later fields depend on earlier answers. */
  steps?: { count: number; dependent: boolean };
};

export const FORM_MODE_LIMITS = {
  inlineMaxFields: 1,
  dialogMinFields: 2,
  dialogMaxFields: 5,
  pageMinFields: 6,
  wizardMinSteps: 3,
  wizardMaxSteps: 5,
} as const;

export type FormModeEffect =
  | "stay-and-show-new-value"
  | "close-focus-changed-row-and-toast"
  | "navigate-to-created-object";

/** inline: stay; dialog and drawer: close, focus the changed row, toast; page and wizard: navigate to the created object (FMD-09). */
export const FORM_MODE_SUCCESS: Readonly<Record<FormMode, FormModeEffect>> =
  Object.freeze({
    inline: "stay-and-show-new-value",
    dialog: "close-focus-changed-row-and-toast",
    drawer: "close-focus-changed-row-and-toast",
    page: "navigate-to-created-object",
    wizard: "navigate-to-created-object",
  });

/** The one recommended mode; the first matching row wins (FMD-01, FMD-05). */
export function recommendFormMode(input: FormModeInput): FormMode {
  const {
    fieldCount,
    reversible = true,
    hasDependencies = false,
    hasSecret = false,
    needsListContext = false,
    reachableByUrl = false,
    scrolls = false,
    steps,
  } = input;
  const L = FORM_MODE_LIMITS;

  if (
    steps &&
    steps.dependent &&
    steps.count >= L.wizardMinSteps &&
    steps.count <= L.wizardMaxSteps
  )
    return "wizard";
  if (reachableByUrl || scrolls) return "page";
  if (fieldCount >= L.pageMinFields)
    return needsListContext ? "drawer" : "page";
  if (
    fieldCount === L.inlineMaxFields &&
    reversible &&
    !hasDependencies &&
    !hasSecret
  )
    return "inline";
  return "dialog";
}
