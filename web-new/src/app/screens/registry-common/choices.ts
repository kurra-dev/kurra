// What the Add dialogs offer: every ecosystem, with Helm split in two because OCI vs chart repository is fixed at
// creation (settings.oci) and decides how the registry is addressed.
import { ecosystemName } from "../package-detail/ecosystem";
import { REGISTRY_ECOSYSTEMS } from "../../lib/types-registries";

export interface Choice {
  /** The URL value: the ecosystem id, or `helm-oci`. */
  id: string;
  label: string;
  ecosystem: string;
  settings?: Record<string, unknown>;
}

const LABELS: Record<string, string> = { docker: "Docker / OCI" };

export const CHOICES: readonly Choice[] = REGISTRY_ECOSYSTEMS.flatMap((e) =>
  e === "helm"
    ? [
        {
          id: "helm",
          label: "Helm (chart repository)",
          ecosystem: "helm",
        },
        {
          id: "helm-oci",
          label: "Helm (OCI registry)",
          ecosystem: "helm",
          settings: { oci: true },
        },
      ]
    : [{ id: e, label: LABELS[e] ?? ecosystemName(e), ecosystem: e }],
);

export const choiceById = (id: string | undefined): Choice | undefined =>
  CHOICES.find((c) => c.id === id);

/** A registry's own choice id (for filters and labels). */
export const choiceIdOf = (r: {
  ecosystem: string;
  settings: Record<string, unknown>;
}) =>
  r.ecosystem === "helm" && r.settings?.oci === true ? "helm-oci" : r.ecosystem;
