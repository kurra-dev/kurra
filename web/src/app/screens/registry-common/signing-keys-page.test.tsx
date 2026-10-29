import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { screen, waitFor, within } from "@testing-library/react";
import { beforeEach, describe, expect, it, vi } from "vitest";

import { renderWithProviders } from "@/test/render";

import type { Registry, SigningKey } from "../../lib/types-registries";
import {
  AT,
  calls,
  failure,
  reg,
  stubRegistriesApi,
  type RegistryWorld,
} from "./registries-stub";
import { SigningKeysSection } from "./signing-keys-section";

const PUBLIC_KEY =
  "-----BEGIN PGP PUBLIC KEY BLOCK-----\n\nmDMEdemo\n-----END PGP PUBLIC KEY BLOCK-----";

const hostedMaven = reg({
  id: "h-maven",
  ecosystem: "maven",
  kind: "hosted",
  display_name: "Internal Maven",
});
const hostedApk = reg({
  id: "h-apk",
  ecosystem: "apk",
  kind: "hosted",
  display_name: "Internal apk",
});
const aptMirror = reg({
  id: "m-apt",
  ecosystem: "apt",
  display_name: "Debian",
});
const dockerMirror = reg({
  id: "m-docker",
  ecosystem: "docker",
  display_name: "Docker Hub",
});

const key = (over: Partial<SigningKey> & { id: string }): SigningKey => ({
  tenant_id: "t1",
  registry_id: "h-maven",
  key_type: "openpgp",
  label: "release",
  public_key: PUBLIC_KEY,
  fingerprint: "DAB19C6C133BA2194EA45927CF4EC4E63970F1E1",
  key_id: "CF4EC4E63970F1E1",
  algorithm: "RSA",
  bits: 4096,
  created_at_key: AT,
  expires_at_key: null,
  added_by: "u1",
  added_at: AT,
  revoked_at: null,
  ...over,
});

function world(over: Partial<RegistryWorld> = {}): RegistryWorld {
  return {
    registries: [hostedMaven, hostedApk, aptMirror, dockerMirror],
    ...over,
  };
}

const keysPath = (id: string) =>
  `/api/v1/tenants/t1/registries/${id}/signing-keys`;

function renderPage(
  registry: Registry,
  w: RegistryWorld,
  props: { canAdmin?: boolean; focusKey?: string } = {},
) {
  const fn = stubRegistriesApi(w);
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  });
  const view = renderWithProviders(
    <QueryClientProvider client={client}>
      <SigningKeysSection
        registry={registry}
        tenantId="t1"
        tenantName="platform-team"
        canAdmin={props.canAdmin ?? true}
        focusKey={props.focusKey}
      />
    </QueryClientProvider>,
    { toast: true },
  );
  return { fn, ...view };
}

type User = ReturnType<typeof renderPage>["user"];

/** The button at the top right of the table opens the dialog that registers a key. */
const openDialog = async (user: User) => {
  await user.click(await screen.findByRole("button", { name: "Register key" }));
  return screen.findByRole("dialog", { name: "Register a key" });
};

const submit = (dialog: HTMLElement, user: User) =>
  user.click(within(dialog).getByRole("button", { name: "Register key" }));

beforeEach(() => {
  vi.stubGlobal(
    "ResizeObserver",
    class {
      observe() {}
      unobserve() {}
      disconnect() {}
    },
  );
});

describe("signing keys page: the table", () => {
  it("is a section of the Edit page with the intro for the registry's kind", async () => {
    renderPage(hostedMaven, world({ signingKeys: [] }));
    const hosted = await screen.findByRole("region", { name: "Signing keys" });
    expect(
      within(hosted).getByRole("heading", { level: 2, name: "Signing keys" }),
    ).toBeInTheDocument();
    expect(hosted).toHaveTextContent("when a file is published");
  });

  it("says a mirror checks its upstream's signatures", async () => {
    renderPage(aptMirror, world({ signingKeys: [] }));
    const mirror = await screen.findByRole("region", { name: "Signing keys" });
    expect(mirror).toHaveTextContent("its upstream's signatures");
  });

  it("counts the keys and lists active keys first, marking a revoked one, which cannot be revoked again", async () => {
    renderPage(
      hostedMaven,
      world({
        signingKeys: [
          key({
            id: "k-old",
            label: "retired",
            revoked_at: "2026-10-01T00:00:00Z",
            added_at: "2026-09-01T00:00:00Z",
          }),
          key({ id: "k-new", label: "release", key_id: "AAAA111122223333" }),
        ],
      }),
    );
    const table = await screen.findByRole("table", {
      name: "Registered signing keys",
    });
    expect(
      await screen.findByText("1 active key, 1 revoked"),
    ).toBeInTheDocument();
    const rows = within(table).getAllByRole("row").slice(1);
    expect(rows).toHaveLength(2);
    expect(rows[0]).toHaveTextContent("release");
    expect(rows[0]).toHaveTextContent("Active");
    expect(rows[0]).toHaveTextContent("AAAA111122223333");
    expect(rows[0]).toHaveTextContent("RSA 4096");
    expect(
      within(rows[0]!).getByRole("button", { name: "Revoke release" }),
    ).toBeInTheDocument();
    expect(rows[1]).toHaveTextContent("retired");
    expect(rows[1]).toHaveTextContent("Revoked");
    expect(
      within(rows[1]!).queryByRole("button", { name: /^Revoke/ }),
    ).toBeNull();
  });

  it("marks an expired key", async () => {
    renderPage(
      hostedMaven,
      world({
        signingKeys: [
          key({ id: "k1", expires_at_key: "2020-01-01T00:00:00Z" }),
        ],
      }),
    );
    const table = await screen.findByRole("table", {
      name: "Registered signing keys",
    });
    await waitFor(() => expect(table).toHaveTextContent("Expired"));
  });

  it("says what no keys means for a hosted registry and for a mirror", async () => {
    const first = renderPage(hostedMaven, world({ signingKeys: [] }));
    expect(await screen.findByText("No signing keys")).toBeInTheDocument();
    expect(
      screen.getByText(/a signature on a published file can't be verified/),
    ).toBeInTheDocument();
    first.unmount();
    renderPage(aptMirror, world({ signingKeys: [] }));
    expect(
      await screen.findByText(
        /what this mirror's upstream publishes can't be verified/,
      ),
    ).toBeInTheDocument();
  });

  it("asks for registries:admin and makes no request without it", () => {
    const { fn } = renderPage(hostedMaven, world(), { canAdmin: false });
    expect(
      screen.getByText(/needs the registries:admin permission/),
    ).toBeInTheDocument();
    expect(calls(fn, "GET", keysPath("h-maven"))).toEqual([]);
    expect(screen.queryByRole("button", { name: "Register key" })).toBeNull();
  });

  it("shows a load failure with a way to try again", async () => {
    renderPage(hostedMaven, world({ signingKeysStatus: 403 }));
    expect(
      await screen.findByText(/Couldn't load signing keys/),
    ).toBeInTheDocument();
    expect(
      screen.getByRole("button", { name: "Try again" }),
    ).toBeInTheDocument();
  });

  it("marks the key a link names", async () => {
    renderPage(
      hostedMaven,
      world({
        signingKeys: [key({ id: "k1" }), key({ id: "k2", label: "other" })],
      }),
      { focusKey: "k2" },
    );
    const table = await screen.findByRole("table", {
      name: "Registered signing keys",
    });
    await waitFor(() =>
      expect(within(table).getAllByRole("row")).toHaveLength(3),
    );
    const rows = within(table).getAllByRole("row").slice(1);
    const linked = rows.filter((r) => within(r).queryByText("Linked"));
    expect(linked).toHaveLength(1);
    expect(linked[0]).toHaveTextContent("other");
  });

  it("will not register a key on a removed registry, but still lists its keys", async () => {
    renderPage(
      { ...hostedMaven, state: "removed" },
      world({ signingKeys: [key({ id: "k1" })] }),
    );
    expect(await screen.findByText("release")).toBeInTheDocument();
    expect(
      screen.getByRole("button", { name: "Register key" }),
    ).toHaveAttribute("aria-disabled", "true");
  });
});

describe("signing keys page: registering", () => {
  it("opens a dialog from the button above the table, registers an OpenPGP key and lists it", async () => {
    const { fn, user } = renderPage(hostedMaven, world({ signingKeys: [] }));
    const dialog = await openDialog(user);
    // OpenPGP is the only kind a Maven registry takes, so there is nothing to choose.
    expect(within(dialog).queryByLabelText(/Kind of key/)).toBeNull();
    await user.type(within(dialog).getByLabelText(/^Public key/), PUBLIC_KEY);
    await submit(dialog, user);
    await waitFor(() =>
      expect(calls(fn, "POST", keysPath("h-maven"))).toEqual([
        { key_type: "openpgp", public_key: PUBLIC_KEY },
      ]),
    );
    expect(await screen.findByText("Registered 1 key")).toBeInTheDocument();
    await waitFor(() =>
      expect(
        screen.queryByRole("dialog", { name: "Register a key" }),
      ).toBeNull(),
    );
    const table = await screen.findByRole("table", {
      name: "Registered signing keys",
    });
    await waitFor(() => expect(table).toHaveTextContent("Active"));
    expect(table).toHaveTextContent("EdDSA 256");
  });

  it("sends the label when there is one", async () => {
    const { fn, user } = renderPage(hostedMaven, world({ signingKeys: [] }));
    const dialog = await openDialog(user);
    await user.type(within(dialog).getByLabelText(/^Label/), "  release  ");
    await user.type(within(dialog).getByLabelText(/^Public key/), PUBLIC_KEY);
    await submit(dialog, user);
    await waitFor(() =>
      expect(calls(fn, "POST", keysPath("h-maven"))).toEqual([
        { key_type: "openpgp", label: "release", public_key: PUBLIC_KEY },
      ]),
    );
  });

  it("asks for the key before sending anything", async () => {
    const { fn, user } = renderPage(hostedMaven, world({ signingKeys: [] }));
    const dialog = await openDialog(user);
    await submit(dialog, user);
    expect(
      await within(dialog).findByText("Paste the public key."),
    ).toBeInTheDocument();
    expect(calls(fn, "POST", keysPath("h-maven"))).toEqual([]);
  });

  it("registers an RSA key on an apk registry, needs the key name, and shows what the server says that changes", async () => {
    const warning =
      "this is the registry's first RSA signing key, which turns signature checking on";
    const { fn, user } = renderPage(
      hostedApk,
      world({ signingKeys: [], addSigningKeyWarnings: [warning] }),
    );
    const dialog = await openDialog(user);
    expect(within(dialog).queryByLabelText(/Kind of key/)).toBeNull();
    expect(
      within(dialog).getByText(/RSA public key as PEM, at least 2048 bits/),
    ).toBeInTheDocument();
    const pem = "-----BEGIN PUBLIC KEY-----\nMIIB\n-----END PUBLIC KEY-----";
    await user.type(within(dialog).getByLabelText(/^Public key/), pem);
    await submit(dialog, user);
    expect(
      await within(dialog).findByText(
        "Enter the key name apk looks the key up by.",
      ),
    ).toBeInTheDocument();
    expect(calls(fn, "POST", keysPath("h-apk"))).toEqual([]);
    await user.type(
      within(dialog).getByLabelText(/^Label/),
      "corp@example.com-5f3a9c10.rsa.pub",
    );
    await submit(dialog, user);
    await waitFor(() =>
      expect(calls(fn, "POST", keysPath("h-apk"))).toEqual([
        {
          key_type: "rsa",
          label: "corp@example.com-5f3a9c10.rsa.pub",
          public_key: pem,
        },
      ]),
    );
    // The dialog stays open on what registering changed, until it is read.
    const notice = await screen.findByRole("dialog");
    expect(await within(notice).findByText(warning)).toBeInTheDocument();
    await user.click(within(notice).getByRole("button", { name: "Done" }));
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
  });

  it("lets a Docker mirror choose between a cosign key and a Notation certificate", async () => {
    const { user } = renderPage(dockerMirror, world({ signingKeys: [] }));
    const dialog = await openDialog(user);
    expect(within(dialog).getByLabelText(/Kind of key/)).toBeInTheDocument();
    expect(
      within(dialog).getByText(/A cosign public key as PEM/),
    ).toBeInTheDocument();
  });

  it("puts the server's complaint about the key under the field and keeps the dialog open", async () => {
    const { user } = renderPage(
      hostedMaven,
      world({
        signingKeys: [],
        addSigningKeyError: () =>
          failure(
            409,
            "conflict",
            "a key with this fingerprint is already registered on this registry",
            [{ field: "public_key", message: "already registered" }],
          ),
      }),
    );
    const dialog = await openDialog(user);
    await user.type(within(dialog).getByLabelText(/^Public key/), PUBLIC_KEY);
    await submit(dialog, user);
    expect(
      await within(dialog).findByText("already registered"),
    ).toBeInTheDocument();
    expect(
      screen.getByRole("dialog", { name: "Register a key" }),
    ).toBeInTheDocument();
  });

  it("says so when the request fails with no field to blame", async () => {
    const { user } = renderPage(
      hostedMaven,
      world({
        signingKeys: [],
        addSigningKeyError: () => failure(500, "internal_error", "boom"),
      }),
    );
    const dialog = await openDialog(user);
    await user.type(within(dialog).getByLabelText(/^Public key/), PUBLIC_KEY);
    await submit(dialog, user);
    expect(
      await within(dialog).findByText(/Couldn't register the key/),
    ).toBeInTheDocument();
  });
});

describe("signing keys page: revoking", () => {
  it("revokes after the key's name is typed, says what that means, and marks the key", async () => {
    const { fn, user } = renderPage(
      hostedMaven,
      world({ signingKeys: [key({ id: "k1", label: "release" })] }),
    );
    await user.click(
      await screen.findByRole("button", { name: "Revoke release" }),
    );
    const dialog = await screen.findByRole("alertdialog");
    expect(dialog).toHaveTextContent("revokes the signing key");
    expect(dialog).toHaveTextContent("stay as they are");
    expect(dialog).toHaveTextContent("can't register this key again");
    expect(
      within(dialog).getByRole("button", { name: "Revoke key" }),
    ).toHaveAttribute("aria-disabled", "true");
    await user.type(within(dialog).getByRole("textbox"), "release");
    await user.click(
      within(dialog).getByRole("button", { name: "Revoke key" }),
    );
    await waitFor(() =>
      expect(
        fn.mock.calls.some(
          ([u, i]) =>
            String(u).endsWith(`${keysPath("h-maven")}/k1/revoke`) &&
            (i as RequestInit).method === "POST",
        ),
      ).toBe(true),
    );
    // The toast, and the live region that announces it.
    expect(
      (
        await screen.findAllByText("Revoked release", undefined, {
          timeout: 4000,
        })
      ).length,
    ).toBeGreaterThan(0);
    const table = await screen.findByRole("table", {
      name: "Registered signing keys",
    });
    await waitFor(() => expect(table).toHaveTextContent("Revoked"));
    expect(within(table).queryByRole("button", { name: /^Revoke/ })).toBeNull();
  });

  it("names a key without a label by its key id", async () => {
    renderPage(
      aptMirror,
      world({
        signingKeys: [
          key({
            id: "k1",
            registry_id: "m-apt",
            label: "",
            key_id: "CF4EC4E63970F1E1",
          }),
        ],
      }),
    );
    expect(
      await screen.findByRole("button", { name: "Revoke CF4EC4E63970F1E1" }),
    ).toBeInTheDocument();
  });
});
