// What the Add dialogs offer: every ecosystem, with Helm split in two because OCI vs chart repository is fixed at
// creation (settings.oci) and decides how the registry is addressed.
import { i18n } from "@lingui/core";
import { msg } from "@lingui/core/macro";

import { ecosystemName } from "../package-detail/ecosystem";
import { REGISTRY_ECOSYSTEMS } from "../../lib/types-registries";
import settingKeys from "./setting-keys.gen.json";

export interface Choice {
  /** The URL value: the ecosystem id, or `helm-oci`. */
  id: string;
  /** Resolved when read, so it follows the active locale. */
  label: string;
  ecosystem: string;
  settings?: Record<string, unknown>;
}

const docker = msg({
  id: "registry-common.choice-docker",
  message: "Docker",
  comment:
    "Option in the ecosystem list: container images, Docker and OCI compatible. The product name Docker stays as written.",
});
const helmClassic = msg({
  id: "registry-common.choice-helm-classic",
  message: "Helm (classic repository)",
  comment:
    "Option in the ecosystem list: Helm charts served from a classic chart repository.",
});
const helmOci = msg({
  id: "registry-common.choice-helm-oci",
  message: "Helm (OCI images)",
  comment:
    "Option in the ecosystem list: Helm charts stored as OCI images. OCI is the container image standard.",
});

export const CHOICES: readonly Choice[] = REGISTRY_ECOSYSTEMS.flatMap((e) =>
  e === "helm"
    ? [
        {
          id: "helm",
          get label() {
            return i18n._(helmClassic);
          },
          ecosystem: "helm",
        },
        {
          id: "helm-oci",
          get label() {
            return i18n._(helmOci);
          },
          ecosystem: "helm",
          settings: { oci: true },
        },
      ]
    : e === "docker"
      ? [
          {
            id: e,
            get label() {
              return i18n._(docker);
            },
            ecosystem: e,
          },
        ]
      : [{ id: e, label: ecosystemName(e), ecosystem: e }],
);

/** The choices by name in the active locale, for the ecosystem list. Read while rendering, as the labels follow the locale. */
export const sortedChoices = (): Choice[] =>
  [...CHOICES].sort((a, b) =>
    a.label.localeCompare(b.label, undefined, {
      sensitivity: "base",
      numeric: true,
    }),
  );

/**
 * The choices a registry of `kind` can be: those with a row of that kind in the delivery capability table. Until the
 * table loads, or if it fails to, the kinds setting-keys.gen.json lists for each ecosystem stand in for it.
 */
export const offeredChoices = (
  kind: string,
  table: readonly { ecosystem: string; kind: string }[] | undefined,
): Choice[] =>
  sortedChoices().filter((c) =>
    table
      ? table.some((e) => e.ecosystem === c.ecosystem && e.kind === kind)
      : Object.hasOwn(kindsByEcosystem[c.ecosystem] ?? {}, kind),
  );

const kindsByEcosystem = settingKeys as Record<string, Record<string, unknown>>;

/** The offered choice with `id`, else the first choice if it is offered, else the first offered one. */
export const pickChoice = (
  id: string | undefined,
  offered: readonly Choice[],
): Choice =>
  offered.find((c) => c.id === id) ??
  offered.find((c) => c.id === CHOICES[0]!.id) ??
  offered[0] ??
  CHOICES[0]!;

export const choiceById = (id: string | undefined): Choice | undefined =>
  CHOICES.find((c) => c.id === id);

/** A registry's own choice id (for filters and labels). */
export const choiceIdOf = (r: {
  ecosystem: string;
  settings: Record<string, unknown>;
}) =>
  r.ecosystem === "helm" && r.settings?.oci === true ? "helm-oci" : r.ecosystem;
