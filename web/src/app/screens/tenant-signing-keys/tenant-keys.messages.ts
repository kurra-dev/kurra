import { useMemo } from "react";
import { plural } from "@lingui/core/macro";
import { useLingui } from "@lingui/react/macro";

/** Copy for Registry > Signing keys, the tenant's keys across every registry, in the active locale. */
export type TenantKeysMessages = ReturnType<typeof useTenantKeysMessages>;

export function useTenantKeysMessages() {
  const { t } = useLingui();
  return useMemo(
    () => ({
      pageTitle: t({
        id: "tenant-signing-keys.page-title",
        message: "Signing keys",
        comment:
          "Heading of the page that lists every signing key the tenant has registered, across all its registries.",
      }),
      documentTitle: t({
        id: "tenant-signing-keys.document-title",
        message: "Signing keys | Kurra",
        comment:
          "Browser tab title of the signing keys page. Kurra is the product name.",
      }),
      routeKey: "registry/signing-keys",
      description: t({
        id: "tenant-signing-keys.description",
        message:
          "The public keys you have registered, each listed once however many registries trust it. Hosted registries check uploads against them, and mirrors check what their upstream publishes. Kurra only verifies signatures and never holds a private key.",
        comment:
          "Description under the heading of the signing keys page. A mirror is a registry that fetches packages from an upstream. Kurra is the product name.",
      }),
      noPermissionTitle: t({
        id: "tenant-signing-keys.no-permission-title",
        message: "You can't view signing keys",
        comment:
          "Title shown when the signed-in person lacks the permission to read signing keys.",
      }),
      noPermissionDescription: t({
        id: "tenant-signing-keys.no-permission-description",
        message:
          "Viewing signing keys needs the registries:admin permission, which a tenant Admin can grant.",
        comment:
          "Body of the no-permission state. Admin is the name of a system role. registries:admin is a permission key shown as written and must not be translated.",
      }),
      tableLabel: t({
        id: "tenant-signing-keys.table-label",
        message: "Signing keys",
        comment:
          "Accessible name of the table that lists the tenant's signing keys.",
      }),
      rowLabel: (name: string) =>
        t({
          id: "tenant-signing-keys.row-label",
          message: `Signing key ${name}`,
          comment:
            "Accessible name of one row of the signing keys table. The placeholder is the key's label or its key id.",
        }),
      filtersLabel: t({
        id: "tenant-signing-keys.filters-label",
        message: "Filter signing keys",
        comment:
          "Accessible name of the toolbar that narrows the list. Filter is a verb here.",
      }),
      searchLabel: t({
        id: "tenant-signing-keys.search-label",
        message: "Search signing keys",
        comment: "Accessible name of the search box. Search is a verb here.",
      }),
      searchPlaceholder: t({
        id: "tenant-signing-keys.search-placeholder",
        message: "Search by name, key id, or registry",
        comment:
          "Placeholder in the search box of the signing keys page. A key id identifies a public key. A registry is where a key is registered.",
      }),
      refreshAction: t({
        id: "tenant-signing-keys.refresh-action",
        message: "Refresh",
        comment: "Button that loads the list of signing keys again. A verb.",
      }),
      searchChip: (q: string) =>
        t({
          id: "tenant-signing-keys.search-chip",
          message: `Search: ${{ q }}`,
          comment:
            "Applied filter chip for the search text. The placeholder is what the person typed.",
        }),
      noMatchTitle: t({
        id: "tenant-signing-keys.no-match-title",
        message: "No signing keys match this search",
        comment: "Title shown when the search hides every signing key.",
      }),
      colRegistries: t({
        id: "tenant-signing-keys.col-registries",
        message: "Registered on",
        comment:
          "Column heading: how many registries a signing key is registered on.",
      }),
      registryCount: (count: number) =>
        t({
          id: "tenant-signing-keys.registry-count",
          message: plural(count, { one: "# registry", other: "# registries" }),
          comment:
            "Cell of the signing keys table: the number of registries the key is registered on, revoked ones not counted.",
        }),
      none: t({
        id: "tenant-signing-keys.none",
        message: "None",
        comment:
          "Cell of the signing keys table for a key that is revoked on every registry it was registered on.",
      }),
      emptyTitle: t({
        id: "tenant-signing-keys.empty-title",
        message: "No signing keys",
        comment: "Title of the empty state of the signing keys page.",
      }),
      emptyDescription: t({
        id: "tenant-signing-keys.empty-description",
        message:
          "Register a key on a hosted registry, or on a mirror of apt, rpm, apk, Maven, Helm or Docker. It is listed here once you do.",
        comment:
          "Body of the empty state of the signing keys page. apt, rpm, apk, Maven, Helm and Docker are product names.",
      }),
      loadErrorTitle: t({
        id: "tenant-signing-keys.load-error-title",
        message: "Couldn't load the signing keys.",
        comment: "Title of the error shown when the signing keys fail to load.",
      }),
      drawerDescription: t({
        id: "tenant-signing-keys.drawer-description",
        message:
          "Where this key is registered. Revoking a key is done on each registry.",
        comment:
          "Description under the title of the panel that shows one signing key.",
      }),
      factRegistries: t({
        id: "tenant-signing-keys.fact-registries",
        message: "Registered on",
        comment:
          "Label of the list, in the panel of a signing key, of the registries it is registered on.",
      }),
      registryKindHosted: t({
        id: "tenant-signing-keys.kind-hosted",
        message: "Hosted",
        comment:
          "Says a registry in the signing key panel is a hosted registry, which stores what a team publishes.",
      }),
      registryKindMirror: t({
        id: "tenant-signing-keys.kind-mirror",
        message: "Mirror",
        comment:
          "Says a registry in the signing key panel is a mirror, which caches packages from an upstream.",
      }),
      revokedOnRegistry: t({
        id: "tenant-signing-keys.revoked-on-registry",
        message: "Revoked",
        comment:
          "Badge next to a registry in the signing key panel: the key was revoked on that registry.",
      }),
      copyFingerprint: t({
        id: "tenant-signing-keys.copy-fingerprint",
        message: "Copy fingerprint",
        comment:
          "Accessible name of the button that copies a key's fingerprint.",
      }),
      copyKeyId: t({
        id: "tenant-signing-keys.copy-key-id",
        message: "Copy key id",
        comment: "Accessible name of the button that copies a key's id.",
      }),
    }),
    [t],
  );
}
