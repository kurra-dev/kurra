import { chooseCreateEditContainer } from "@/components/create-edit-form";

/** The form control name of a registry setting. A server refusal of `settings.<key>` lands on this name. */
export const settingName = (key: string) => `setting_${key}`;

/** Controls in the Add form, a mirror's or a hosted registry's: ecosystem, name, slug, then the upstream and credential (a mirror) or the retention and strict mode (hosted), then delivery. */
export const CREATE_FIELD_COUNT = 6;

/** CEF-01: up to five controls is a dialog, six or more a page. The screen asks this to choose its layout for Add (Edit is always a page). */
export const usesPage = (fieldCount: number) =>
  chooseCreateEditContainer(fieldCount) === "page";
