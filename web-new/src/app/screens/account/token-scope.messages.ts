import { useMemo } from "react";
import { useLingui } from "@lingui/react/macro";

// Copy shared by the places that choose which registries a token reaches (the create token page and the Terraform
// login page) and by the expanded token row that shows them.
export function useTokenScopeMessages() {
  const { t } = useLingui();
  return useMemo(
    () => ({
      registriesLabel: t({
        id: "token-scope.registries-label",
        message: "Registries",
        comment:
          "Label of the field where you choose which registries a token can reach.",
      }),
      registriesPlaceholder: t({
        id: "token-scope.registries-placeholder",
        message: "All registries",
        comment:
          "Shown in the registries field when none is chosen, meaning the token can reach every registry in the tenant.",
      }),
      registriesHelp: t({
        id: "token-scope.registries-help",
        message:
          "Leave empty to allow every registry in this tenant, including ones created later.",
        comment: "Helper text under the registries field of a token.",
      }),
      registriesLoadFailed: t({
        id: "token-scope.registries-load-failed",
        message: "Couldn't load registries",
        comment:
          "Shown in the registries field when the list of registries fails to load.",
      }),
      detailAllRegistries: t({
        id: "token-scope.detail-all-registries",
        message: "Every registry in this tenant, including ones created later",
        comment:
          "Value of Registries in an expanded token row when the token isn't limited to chosen registries.",
      }),
      detailRegistryGone: t({
        id: "token-scope.detail-registry-gone",
        message: "Deleted or not visible to you",
        comment:
          "Shown after a registry id in an expanded token row when its name can't be found: the registry was deleted or the person can't view registries.",
      }),
      detailNoPermissions: t({
        id: "token-scope.detail-no-permissions",
        message: "None",
        comment:
          "Value of Permissions in an expanded token row when the token holds no permission.",
      }),
      detailPermissions: t({
        id: "token-scope.detail-permissions",
        message: "Permissions",
        comment:
          "Term in an expanded token row before the permission keys the token holds.",
      }),
    }),
    [t],
  );
}
