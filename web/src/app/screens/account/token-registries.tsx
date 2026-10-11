import { useMemo } from "react";

import { MultiSelect, type MultiSelectOption } from "@/components/multi-select";

import { useRegistries } from "../../lib/queries/registries";
import { ecosystemLabel } from "../package-browser/ecosystem-map";
import { useTokenScopeMessages } from "./token-scope.messages";

/**
 * The tenant's live registries, mirrors and hosted, as options grouped by ecosystem. One kind failing (hosted needs the
 * Enterprise plan) leaves the other usable; only both failing is an error.
 */
function useRegistryOptions(tenantId: string) {
  const mirrors = useRegistries(tenantId, "mirror", ["active"], true);
  const hosted = useRegistries(tenantId, "hosted", ["active"], true);
  const options = useMemo<MultiSelectOption[]>(
    () =>
      [...mirrors.rows, ...hosted.rows]
        .map((r) => ({
          value: r.id,
          label: r.display_name,
          group: ecosystemLabel(r.ecosystem),
        }))
        .sort(
          (a, b) =>
            a.group.localeCompare(b.group) || a.label.localeCompare(b.label),
        ),
    [mirrors.rows, hosted.rows],
  );
  return {
    options,
    pending: mirrors.isPending || hosted.isPending,
    failed: mirrors.allFailed && hosted.allFailed,
    retry: () => {
      mirrors.refetch();
      hosted.refetch();
    },
  };
}

/** The registries a token reaches. None chosen means all of them, so the placeholder says so. */
export function RegistryMultiSelect({
  tenantId,
  value,
  onValueChange,
  name,
}: {
  tenantId: string;
  value: readonly string[];
  onValueChange: (value: readonly string[]) => void;
  name?: string;
}) {
  const t = useTokenScopeMessages();
  const { options, pending, failed, retry } = useRegistryOptions(tenantId);
  return (
    <MultiSelect
      {...(name ? { name } : {})}
      options={options}
      value={value}
      onValueChange={onValueChange}
      placeholder={t.registriesPlaceholder}
      {...(failed
        ? {
            status: "error" as const,
            error: { message: t.registriesLoadFailed, onRetry: retry },
          }
        : { status: pending ? ("loading" as const) : ("ready" as const) })}
    />
  );
}
