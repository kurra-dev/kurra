import { chooseCreateEditContainer } from "@/components/create-edit-form";

import type { Registry, RegistryKind } from "../../lib/types-registries";
import { settingFields } from "./settings-model";

/** The form control name of a registry setting. A server refusal of `settings.<key>` lands on this name. */
export const settingName = (key: string) => `setting_${key}`;

/** Controls in the Add form: ecosystem, name, slug, then the upstream and credential (a mirror) or the retention (hosted), then delivery. */
export const createFieldCount = (kind: RegistryKind) =>
  kind === "mirror" ? 6 : 5;

/** Controls in the Edit form: its fixed ones, the ecosystem's settings and the delivery mode every registry has. */
export const editFieldCount = (registry: Registry) =>
  (registry.kind === "mirror" ? 4 : 3) +
  settingFields(registry.ecosystem, registry.kind, registry.settings).length +
  1;

/** CEF-01: up to five controls is a dialog, six or more a page. The screen asks this to choose its layout. */
export const usesPage = (fieldCount: number) =>
  chooseCreateEditContainer(fieldCount) === "page";
