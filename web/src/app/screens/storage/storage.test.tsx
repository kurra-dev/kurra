import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { screen, waitFor, within } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import { untranslatedText } from "@/test/pseudo";
import { axe, renderWithProviders } from "@/test/render";

import { AuthProvider } from "../../lib/auth";
import type { Me } from "../../lib/types";
import type {
  BucketConnectionTest,
  SetBucketInput,
  TenantBucket,
} from "../../lib/types-storage";
import { ObjectStorage } from "./storage";

const writer: Me = {
  user_id: "u1",
  role: "admin",
  permissions: ["bucket:read", "bucket:write", "bucket:test"],
  tenant: { id: "t1", name: "platform-team", slug: "p" },
  organization: { id: "o1", name: "Acme" },
  org_role: null,
  login: "ada",
  name: "Ada",
};
const reader: Me = { ...writer, permissions: ["bucket:read"] };
const nobody: Me = { ...writer, permissions: ["artifacts:read"] };

const AT = "2026-03-01T10:00:00Z";
const TRUST = JSON.stringify(
  {
    Version: "2012-10-17",
    Statement: [{ Effect: "Allow", Action: "sts:AssumeRole" }],
  },
  null,
  2,
);
const BUCKET_POLICY = JSON.stringify(
  {
    Version: "2012-10-17",
    Statement: [
      {
        Sid: "KurraListBucket",
        Effect: "Allow",
        Principal: { AWS: "arn:aws:iam::123456789012:role/kurra" },
        Action: ["s3:ListBucket"],
        Resource: "arn:aws:s3:::acme-kurra",
      },
    ],
  },
  null,
  2,
);

const assumeRole = (over: Partial<TenantBucket> = {}): TenantBucket => ({
  tenant_id: "t1",
  bucket: "acme-kurra",
  region: "eu-west-1",
  auth_mode: "assume_role",
  role_arn: "arn:aws:iam::123456789012:role/kurra",
  external_id: "ext-1",
  created_at: AT,
  trust_policy: TRUST,
  bucket_policy: BUCKET_POLICY,
  can_presign: true,
  has_content: false,
  ...over,
});
const staticKeys = (over: Partial<TenantBucket> = {}): TenantBucket => ({
  tenant_id: "t1",
  bucket: "acme-kurra",
  region: "us-east-1",
  auth_mode: "static",
  endpoint: "https://s3.example.com",
  force_path_style: true,
  access_key_id: "AKIAEXAMPLE",
  created_at: AT,
  can_presign: true,
  has_content: false,
  ...over,
});

const SA = "storage@acme-prod.iam.gserviceaccount.com";
const GCP_COMMANDS = [
  `gcloud iam service-accounts add-iam-policy-binding ${SA} --project=acme-prod --member=serviceAccount:kurra@kurra.iam.gserviceaccount.com --role=roles/iam.serviceAccountTokenCreator`,
  `gcloud storage buckets add-iam-policy-binding gs://acme-kurra --member=serviceAccount:${SA} --role=roles/storage.objectUser`,
  "printf '%s' 't1' | gcloud storage cp - gs://acme-kurra/.kurra/claim",
];
const gcpSetupOf = (bucket: string) => ({
  kurra_service_account: "kurra@kurra.iam.gserviceaccount.com",
  claim_object: `gs://${bucket}/.kurra/claim`,
  claim_value: "t1",
  commands: GCP_COMMANDS,
});
const gcpBucket = (over: Partial<TenantBucket> = {}): TenantBucket => ({
  tenant_id: "t1",
  bucket: "acme-kurra",
  region: "",
  auth_mode: "gcp_service_account",
  service_account: SA,
  external_id: "ext-1",
  created_at: AT,
  gcp_setup: gcpSetupOf("acme-kurra"),
  can_presign: false,
  has_content: false,
  ...over,
});

const SECRET = "wJalrXUtnFEMI-s3cr3t-value";

const failure = (
  status: number,
  code: string,
  message: string,
  details?: { field: string; message: string }[],
) =>
  new Response(JSON.stringify({ error: { code, message, details } }), {
    status,
    headers: { "content-type": "application/json" },
  });
const json = (body: unknown, status = 200) =>
  new Response(JSON.stringify(body), {
    status,
    headers: { "content-type": "application/json" },
  });

interface World {
  bucket: TenantBucket | null;
  put?: () => Response | undefined;
  test?: BucketConnectionTest;
  testStatus?: number;
  deleteError?: () => Response;
  policies?: (roleArn: string) => Response;
}

function stub(world: World) {
  const fn = vi.fn(async (input: string, init?: RequestInit) => {
    const url = new URL(input, "http://x");
    const method = init?.method ?? "GET";
    if (url.pathname === "/api/v1/tenants/t1/bucket/test-connection")
      return world.testStatus
        ? failure(world.testStatus, "internal_error", "boom")
        : json(world.test);
    if (url.pathname === "/api/v1/tenants/t1/bucket/assume-role-policies") {
      const { role_arn } = JSON.parse(String(init?.body)) as { role_arn: string };
      return world.policies
        ? world.policies(role_arn)
        : json({
            external_id: "ext-kept",
            trust_policy: `{"ExternalId":"ext-kept"}`,
            bucket_policy: `{"Principal":"${role_arn}"}`,
          });
    }
    if (url.pathname === "/api/v1/tenants/t1/bucket/gcp-setup") {
      const { bucket } = JSON.parse(String(init?.body)) as { bucket: string };
      return json(gcpSetupOf(bucket));
    }
    if (url.pathname !== "/api/v1/tenants/t1/bucket") return json({}, 404);
    if (method === "PUT") {
      const refusal = world.put?.();
      if (refusal) return refusal;
      const body = JSON.parse(String(init?.body)) as SetBucketInput;
      // The server answers with the configuration, never the secret.
      const { secret_access_key: _secret, ...rest } = body;
      void _secret;
      world.bucket = {
        ...(body.auth_mode === "static"
          ? staticKeys(rest)
          : body.auth_mode === "gcp_service_account"
            ? gcpBucket(rest)
            : assumeRole(rest)),
        has_content: world.bucket?.has_content ?? false,
      } as TenantBucket;
      return json(world.bucket);
    }
    if (method === "DELETE") {
      if (world.deleteError) return world.deleteError();
      world.bucket = null;
      return new Response(null, { status: 204 });
    }
    return world.bucket
      ? json(world.bucket)
      : failure(404, "bucket_not_configured", "no storage configured");
  });
  vi.stubGlobal("fetch", fn);
  return fn;
}

const bodies = (
  fn: ReturnType<typeof stub>,
  method: string,
  path = "/api/v1/tenants/t1/bucket",
) =>
  fn.mock.calls
    .filter(
      ([u, init]) =>
        new URL(String(u), "http://x").pathname === path &&
        ((init as RequestInit | undefined)?.method ?? "GET") === method,
    )
    .map(([, init]) =>
      JSON.parse(String((init as RequestInit | undefined)?.body ?? "null")),
    );

function render(me: Me = writer, locale?: string) {
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  });
  return renderWithProviders(
    <QueryClientProvider client={client}>
      <AuthProvider me={me}>
        <ObjectStorage />
      </AuthProvider>
    </QueryClientProvider>,
    { toast: true, ...(locale ? { locale } : {}) },
  );
}
type User = ReturnType<typeof render>["user"];

beforeEach(() => {
  vi.stubGlobal(
    "ResizeObserver",
    class {
      observe() { }
      unobserve() { }
      disconnect() { }
    },
  );
  vi.stubGlobal(
    "IntersectionObserver",
    class {
      observe() { }
      unobserve() { }
      disconnect() { }
      takeRecords() {
        return [];
      }
    },
  );
});
afterEach(() => {
  vi.unstubAllGlobals();
});

const form = async () => {
  await screen.findByRole("heading", { level: 1, name: "Object storage" });
  await waitFor(() =>
    expect(document.querySelector('form[data-variant="page"]')).not.toBeNull(),
  );
  return document.querySelector<HTMLElement>('form[data-variant="page"]')!;
};
const save = (page: HTMLElement) =>
  within(page).getByRole("button", { name: /^Save/ });
const type = async (user: User, page: HTMLElement, label: RegExp, v: string) => {
  const input = within(page).getByLabelText(label);
  await user.clear(input);
  await user.type(input, v);
};

describe("Object storage: reading", () => {
  it("says no permission without bucket:read, and asks for nothing", async () => {
    const fn = stub({ bucket: assumeRole() });
    render(nobody);
    expect(
      await screen.findByText("You can't view object storage"),
    ).toBeInTheDocument();
    expect(fn).not.toHaveBeenCalled();
  });

  it("shows the saved configuration and that this storage can presign", async () => {
    stub({ bucket: assumeRole() });
    render();
    const page = await form();
    expect(within(page).getByLabelText(/^Bucket/)).toHaveValue("acme-kurra");
    expect(within(page).getByLabelText(/^Region/)).toHaveValue("eu-west-1");
    expect(within(page).getByLabelText(/^Role ARN/)).toHaveValue(
      "arn:aws:iam::123456789012:role/kurra",
    );
    expect(
      screen.getByText(/This bucket has a public endpoint/),
    ).toBeInTheDocument();
  });

  it("says when the storage can't presign", async () => {
    stub({ bucket: assumeRole({ can_presign: false }) });
    render();
    await form();
    expect(
      await screen.findByText(/This bucket has no public endpoint, so registries/),
    ).toBeInTheDocument();
  });

  it("shows an error with a retry when the read fails", async () => {
    vi.stubGlobal(
      "fetch",
      vi.fn(async () => failure(500, "internal_error", "boom")),
    );
    render();
    expect(await screen.findByText("Couldn't load object storage.")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Try again" })).toBeInTheDocument();
  });

  it("has no axe violations", async () => {
    stub({ bucket: assumeRole() });
    const { container } = render();
    await form();
    expect(await axe(container)).toHaveNoViolations();
  });
});

describe("Object storage: not configured", () => {
  it("warns that nothing can be fetched, and offers a blank form", async () => {
    stub({ bucket: null });
    render();
    const page = await form();
    expect(
      screen.getByText("No object storage is configured"),
    ).toBeInTheDocument();
    expect(
      screen.getByText(/Nothing can be fetched or published until you save/),
    ).toBeInTheDocument();
    expect(within(page).getByLabelText(/^Bucket/)).toHaveValue("");
    expect(
      within(page).getByRole("button", { name: "Save object storage" }),
    ).toBeInTheDocument();
    // Nothing to test or remove yet.
    expect(screen.queryByRole("button", { name: "Test connection" })).toBeNull();
    expect(
      screen.queryByRole("button", { name: "Remove object storage" }),
    ).toBeNull();
  });

  it("tells someone who can't change it to ask a tenant admin", async () => {
    stub({ bucket: null });
    render(reader);
    await form();
    expect(
      await screen.findByText(/until a tenant admin sets it up/),
    ).toBeInTheDocument();
  });

  it("validates before sending: bucket, region and role", async () => {
    const fn = stub({ bucket: null });
    const { user } = render();
    const page = await form();
    await user.click(
      within(page).getByRole("button", { name: "Save object storage" }),
    );
    // Three problems: the summary lists them, and each field says its own.
    expect(
      await within(page).findAllByText("Enter a bucket name."),
    ).not.toHaveLength(0);
    expect(within(page).getAllByText("Enter a region.")).not.toHaveLength(0);
    expect(
      within(page).getAllByText(/Enter an ARN such as arn:aws:iam/),
    ).not.toHaveLength(0);
    expect(within(page).getByLabelText(/^Bucket/)).toHaveAttribute(
      "aria-invalid",
      "true",
    );
    expect(bodies(fn, "PUT")).toEqual([]);
  });

  it("saves an assumed role and then shows the two policies to paste, each with a copy button", async () => {
    const fn = stub({ bucket: null });
    const { user } = render();
    const page = await form();
    await type(user, page, /^Bucket/, "acme-kurra");
    await type(user, page, /^Region/, "eu-west-1");
    await type(
      user,
      page,
      /^Role ARN/,
      "arn:aws:iam::123456789012:role/kurra",
    );
    await user.click(
      within(page).getByRole("button", { name: "Save object storage" }),
    );
    await waitFor(() =>
      expect(bodies(fn, "PUT")).toEqual([
        {
          bucket: "acme-kurra",
          region: "eu-west-1",
          auth_mode: "assume_role",
          role_arn: "arn:aws:iam::123456789012:role/kurra",
        },
      ]),
    );
    expect(await screen.findByText("Saved object storage")).toBeInTheDocument();
    const policies = await screen.findByRole("region", { name: "AWS policies" });
    expect(
      within(policies).getByRole("button", { name: /Copy.*Trust policy JSON/ }),
    ).toBeInTheDocument();
    expect(
      within(policies).getByRole("button", { name: /Copy.*Bucket policy JSON/ }),
    ).toBeInTheDocument();
    expect(policies).toHaveTextContent("sts:AssumeRole");
    expect(policies).toHaveTextContent("KurraListBucket");
  });
});

describe("Object storage: access key", () => {
  const openStatic = async (user: User) => {
    const page = await form();
    await user.click(within(page).getByRole("combobox", { name: /^Authentication/ }));
    await user.click(await screen.findByRole("option", { name: "Access key" }));
    return page;
  };

  it("sends the key and secret, keeps path-style and endpoint, and never echoes the secret", async () => {
    const fn = stub({ bucket: null });
    const { user } = render();
    const page = await openStatic(user);
    await type(user, page, /^Bucket/, "acme-kurra");
    await type(user, page, /^Region/, "us-east-1");
    await type(user, page, /^Endpoint/, "https://s3.example.com");
    await user.click(within(page).getByRole("switch", { name: /path-style/ }));
    await type(user, page, /^Access key ID/, "AKIAEXAMPLE");
    await user.type(within(page).getByLabelText(/^Secret access key/), SECRET);
    await user.click(
      within(page).getByRole("button", { name: "Save object storage" }),
    );
    await waitFor(() =>
      expect(bodies(fn, "PUT")).toEqual([
        {
          bucket: "acme-kurra",
          region: "us-east-1",
          auth_mode: "static",
          endpoint: "https://s3.example.com",
          force_path_style: true,
          access_key_id: "AKIAEXAMPLE",
          secret_access_key: SECRET,
        },
      ]),
    );
    await screen.findByText("Saved object storage");
    // The saved state shows that a secret exists, never what it is: not in the page, not in a field.
    await waitFor(() =>
      expect(screen.getByLabelText(/^Secret access key/)).toHaveValue(""),
    );
    expect(document.body.textContent).not.toContain(SECRET);
    for (const input of document.querySelectorAll("input"))
      expect((input as HTMLInputElement).value).not.toContain(SECRET);
    expect(
      screen.getByText(/A secret access key is saved/),
    ).toBeInTheDocument();
    // Static keys have no AWS policies to show.
    expect(screen.queryByRole("region", { name: "AWS policies" })).toBeNull();
  });

  it("asks for the secret on every save, because the server never returns it", async () => {
    const fn = stub({ bucket: staticKeys() });
    const { user } = render();
    const page = await form();
    expect(within(page).getByLabelText(/^Secret access key/)).toHaveValue("");
    expect(
      within(page).getByText(/A secret access key is saved/),
    ).toBeInTheDocument();
    await type(user, page, /^Region/, "eu-west-2");
    await user.click(save(page));
    expect(
      await within(page).findByText(/Enter the secret access key again/),
    ).toBeInTheDocument();
    expect(bodies(fn, "PUT")).toEqual([]);
    await user.type(within(page).getByLabelText(/^Secret access key/), SECRET);
    await user.click(save(page));
    await waitFor(() => expect(bodies(fn, "PUT")).toHaveLength(1));
    expect(bodies(fn, "PUT")[0]).toMatchObject({
      region: "eu-west-2",
      secret_access_key: SECRET,
    });
  });

  it("requires the access key id and the secret on a new configuration", async () => {
    stub({ bucket: null });
    const { user } = render();
    const page = await openStatic(user);
    await user.click(
      within(page).getByRole("button", { name: "Save object storage" }),
    );
    expect(
      await within(page).findAllByText("Enter the access key ID."),
    ).not.toHaveLength(0);
    expect(
      within(page).getAllByText("Enter the secret access key."),
    ).not.toHaveLength(0);
  });

  it("keeps an owner's approval of a private address as it was", async () => {
    const fn = stub({ bucket: staticKeys({ allow_private_endpoint: true }) });
    const { user } = render();
    const page = await form();
    await user.type(within(page).getByLabelText(/^Secret access key/), SECRET);
    await type(user, page, /^Region/, "eu-west-2");
    await user.click(save(page));
    await waitFor(() => expect(bodies(fn, "PUT")).toHaveLength(1));
    expect(bodies(fn, "PUT")[0]).toMatchObject({ allow_private_endpoint: true });
  });
});

describe("Object storage: addresses", () => {
  const fillRequired = async (user: User, page: HTMLElement) => {
    await type(user, page, /^Bucket/, "acme-kurra");
    await type(user, page, /^Region/, "eu-west-1");
    await type(
      user,
      page,
      /^Role ARN/,
      "arn:aws:iam::123456789012:role/kurra",
    );
  };

  it("explains the public endpoint in the words of the design", async () => {
    stub({ bucket: null });
    render();
    const page = await form();
    expect(page).toHaveTextContent(
      "The address your clients use to download directly, if it differs from the address Kurra uses. For example, an external load balancer in front of storage that runs inside your cluster.",
    );
  });

  it.each([
    ["https://storage.example.com/bucket", /Remove the path, query and fragment/],
    ["https://storage.example.com/?x=1", /Remove the path, query and fragment/],
    ["https://user:pw@storage.example.com", /Remove the user name and password/],
    ["ftp://storage.example.com", /Use an https address/],
    ["not an address", /Enter an address such as https:\/\/storage\.example\.com/],
  ])("refuses the public endpoint %s before sending", async (value, message) => {
    const fn = stub({ bucket: null });
    const { user } = render();
    const page = await form();
    await fillRequired(user, page);
    await type(user, page, /^Public endpoint/, value);
    await user.click(
      within(page).getByRole("button", { name: "Save object storage" }),
    );
    expect(await within(page).findByText(message)).toBeInTheDocument();
    expect(bodies(fn, "PUT")).toEqual([]);
  });

  it.each(["https://localhost", "https://s3.localhost"])(
    "sends the public endpoint %s, on the console's own domain",
    async (value) => {
      const fn = stub({ bucket: null });
      const { user } = render();
      const page = await form();
      await fillRequired(user, page);
      await type(user, page, /^Public endpoint/, value);
      await user.click(
        within(page).getByRole("button", { name: "Save object storage" }),
      );
      await waitFor(() => expect(bodies(fn, "PUT")).toHaveLength(1));
      expect(bodies(fn, "PUT")[0]).toMatchObject({ public_endpoint: value });
    },
  );

  it("warns about http but leaves the decision to the server", async () => {
    const fn = stub({ bucket: null });
    const { user } = render();
    const page = await form();
    await fillRequired(user, page);
    await type(user, page, /^Public endpoint/, "http://storage.internal.example");
    expect(
      await within(page).findByText(/This address uses http/),
    ).toBeInTheDocument();
    await user.click(
      within(page).getByRole("button", { name: "Save object storage" }),
    );
    await waitFor(() =>
      expect(bodies(fn, "PUT")[0]).toMatchObject({
        public_endpoint: "http://storage.internal.example",
      }),
    );
  });

  it("accepts a plain https address", async () => {
    const fn = stub({ bucket: null });
    const { user } = render();
    const page = await form();
    await fillRequired(user, page);
    await type(user, page, /^Public endpoint/, "https://storage.example.com");
    await user.click(
      within(page).getByRole("button", { name: "Save object storage" }),
    );
    await waitFor(() =>
      expect(bodies(fn, "PUT")[0]).toMatchObject({
        public_endpoint: "https://storage.example.com",
      }),
    );
  });

  it("shows the server's refusal of the public endpoint on its field", async () => {
    stub({
      bucket: null,
      put: () =>
        failure(422, "validation_error", "bucket config is invalid", [
          {
            field: "public_endpoint",
            message: "must use https: signed URLs sent over http can be read on the wire",
          },
        ]),
    });
    const { user } = render();
    const page = await form();
    await fillRequired(user, page);
    await type(user, page, /^Public endpoint/, "http://storage.example.com");
    await user.click(
      within(page).getByRole("button", { name: "Save object storage" }),
    );
    expect(
      await within(page).findByText(
        "must use https: signed URLs sent over http can be read on the wire",
      ),
    ).toBeInTheDocument();
  });
});

describe("Object storage: Google Cloud Storage", () => {
  const SETUP = "/api/v1/tenants/t1/bucket/gcp-setup";
  const openGCP = async (user: User) => {
    const page = await form();
    await user.click(within(page).getByRole("combobox", { name: /^Authentication/ }));
    await user.click(await screen.findByRole("option", { name: "Google service account" }));
    return page;
  };
  const panel = () => screen.getByRole("region", { name: "Google Cloud setup" });

  it("asks only for the bucket and service account, gets the setup commands, then saves", async () => {
    const fn = stub({ bucket: null });
    const { user } = render();
    const page = await openGCP(user);
    expect(within(page).queryByLabelText(/^Region/)).toBeNull();
    expect(within(page).queryByLabelText(/^Endpoint/)).toBeNull();
    expect(within(panel()).getByRole("button", { name: "Get the setup commands" })).toHaveAttribute("aria-disabled", "true");

    await type(user, page, /^Bucket/, "acme-kurra");
    await type(user, page, /^Service account/, SA);
    await user.click(within(panel()).getByRole("button", { name: "Get the setup commands" }));
    await waitFor(() => expect(panel()).toHaveTextContent("gs://acme-kurra/.kurra/claim"));
    expect(bodies(fn, "POST", SETUP)).toEqual([{ bucket: "acme-kurra", service_account: SA }]);
    expect(bodies(fn, "PUT")).toEqual([]);

    await user.click(within(page).getByRole("button", { name: "Save object storage" }));
    await waitFor(() =>
      expect(bodies(fn, "PUT")).toEqual([
        { bucket: "acme-kurra", region: "", auth_mode: "gcp_service_account", service_account: SA },
      ]),
    );
    await screen.findByText("Saved object storage");
    await waitFor(() => expect(panel()).toHaveTextContent(/Keep them in place/));
  });

  it("drops commands got for another bucket than the one in the form", async () => {
    stub({ bucket: null });
    const { user } = render();
    const page = await openGCP(user);
    await type(user, page, /^Bucket/, "acme-kurra");
    await type(user, page, /^Service account/, SA);
    await user.click(within(panel()).getByRole("button", { name: "Get the setup commands" }));
    await waitFor(() => expect(panel()).toHaveTextContent("gcloud"));
    await user.type(within(page).getByLabelText(/^Bucket/), "-2");
    expect(panel()).not.toHaveTextContent("gcloud");
  });

  it("refuses a service account that isn't a Google one before sending", async () => {
    const fn = stub({ bucket: null });
    const { user } = render();
    const page = await openGCP(user);
    await type(user, page, /^Bucket/, "acme-kurra");
    await type(user, page, /^Service account/, "storage@example.com");
    await user.click(within(page).getByRole("button", { name: "Save object storage" }));
    await within(page).findByText("Enter a service account email that ends in .gserviceaccount.com.");
    expect(bodies(fn, "PUT")).toEqual([]);
  });

  it("shows the server's claim refusal on the bucket field", async () => {
    const claim = "The bucket has no claim object. Upload .kurra/claim holding this tenant's ID.";
    stub({
      bucket: null,
      put: () => failure(422, "validation_error", "kurra can't confirm this bucket is this tenant's", [{ field: "bucket", message: claim }]),
    });
    const { user } = render();
    const page = await openGCP(user);
    await type(user, page, /^Bucket/, "acme-kurra");
    await type(user, page, /^Service account/, SA);
    await user.click(within(page).getByRole("button", { name: "Save object storage" }));
    await within(page).findByText(claim);
  });

  it("shows the saved bucket's commands without asking for them", async () => {
    const fn = stub({ bucket: gcpBucket() });
    render();
    await form();
    await waitFor(() => expect(panel()).toHaveTextContent("gs://acme-kurra/.kurra/claim"));
    expect(bodies(fn, "POST", SETUP)).toEqual([]);
    expect(screen.queryByRole("region", { name: "AWS policies" })).toBeNull();
  });
});

describe("Object storage: refusals", () => {
  it.each([
    "another tenant already uses this bucket; each tenant needs a bucket of its own",
    "the bucket name can't change once this tenant has stored content; switching a tenant to a different bucket isn't supported",
    "the new endpoint, region don't reach this tenant's bucket: the bucket they reach belongs to another tenant",
  ])("shows the server's conflict unchanged: %s", async (message) => {
    stub({
      bucket: assumeRole(),
      put: () => failure(409, "conflict", message),
    });
    const { user } = render();
    const page = await form();
    await type(user, page, /^Region/, "eu-west-2");
    await user.click(save(page));
    const alert = await within(page).findByRole("alert");
    expect(alert).toHaveTextContent(message);
    // What was typed stays.
    expect(within(page).getByLabelText(/^Region/)).toHaveValue("eu-west-2");
  });
});

describe("Object storage: stored content", () => {
  it("fixes the bucket name, says why, and makes removal unavailable", async () => {
    stub({ bucket: assumeRole({ has_content: true }) });
    render();
    const page = await form();
    expect(within(page).getByLabelText(/^Bucket/)).toHaveAttribute("readonly");
    expect(page).toHaveTextContent(
      "This tenant has stored content, so the bucket can't change. Switching to a different bucket isn't supported.",
    );
    // Everything else stays editable.
    expect(within(page).getByLabelText(/^Region/)).not.toHaveAttribute("readonly");
    expect(
      screen.getByRole("button", { name: "Remove object storage" }),
    ).toHaveAttribute("aria-disabled", "true");
  });
});

describe("Object storage: switching a bucket with content to a role", () => {
  const ROLE = "arn:aws:iam::123456789012:role/kurra-bucket";
  const POLICIES = "/api/v1/tenants/t1/bucket/assume-role-policies";
  const toRole = async (user: User) => {
    const page = await form();
    await user.click(within(page).getByRole("combobox", { name: /^Authentication/ }));
    await user.click(await screen.findByRole("option", { name: "Assume an AWS role" }));
    return page;
  };
  const panel = () => screen.getByRole("region", { name: "AWS policies for the switch" });

  it("gets the role's policies before the save, and saving is left to the person", async () => {
    const fn = stub({ bucket: staticKeys({ has_content: true }) });
    const { user } = render();
    const page = await toRole(user);
    expect(page).toHaveTextContent(/checks it can read the bucket through the role before it switches/);
    const get = within(panel()).getByRole("button", { name: "Get the policies" });
    expect(get).toHaveAttribute("aria-disabled", "true");

    await type(user, page, /^Role ARN/, ROLE);
    await user.click(within(panel()).getByRole("button", { name: "Get the policies" }));
    const policies = await screen.findByRole("region", { name: "AWS policies" });
    expect(policies).toHaveTextContent("Then save the form to switch.");
    expect(policies).toHaveTextContent(`{"ExternalId":"ext-kept"}`);
    expect(policies).toHaveTextContent(ROLE);
    expect(bodies(fn, "POST", POLICIES)).toEqual([{ role_arn: ROLE }]);
    expect(bodies(fn, "PUT")).toEqual([]);
  });

  it("drops policies got for another role ARN than the one in the form", async () => {
    stub({ bucket: staticKeys({ has_content: true }) });
    const { user } = render();
    const page = await toRole(user);
    await type(user, page, /^Role ARN/, ROLE);
    await user.click(within(panel()).getByRole("button", { name: "Get the policies" }));
    await screen.findByRole("region", { name: "AWS policies" });
    await user.type(within(page).getByLabelText(/^Role ARN/), "-2");
    expect(screen.queryByRole("region", { name: "AWS policies" })).toBeNull();
    expect(within(panel()).getByRole("button", { name: "Get the policies" })).not.toHaveAttribute("aria-disabled");
  });

  it("says why the policies couldn't be got", async () => {
    stub({
      bucket: staticKeys({ has_content: true }),
      policies: () => failure(409, "conflict", "this bucket has no external ID yet; save it once to generate one"),
    });
    const { user } = render();
    const page = await toRole(user);
    await type(user, page, /^Role ARN/, ROLE);
    await user.click(within(panel()).getByRole("button", { name: "Get the policies" }));
    expect(
      await within(panel()).findByText(
        "Couldn't get the policies. this bucket has no external ID yet; save it once to generate one",
      ),
    ).toBeInTheDocument();
  });

  it("shows the server's refusal when the role can't read the bucket yet", async () => {
    const message = "the new auth_mode, role_arn don't reach this tenant's bucket: kurra couldn't read its ownership marker";
    stub({ bucket: staticKeys({ has_content: true }), put: () => failure(409, "conflict", message) });
    const { user } = render();
    const page = await toRole(user);
    await type(user, page, /^Role ARN/, ROLE);
    await user.click(save(page));
    expect(await within(page).findByRole("alert")).toHaveTextContent(message);
  });

  it("asks for nothing when the bucket holds no content or already uses a role", async () => {
    stub({ bucket: staticKeys() });
    const { user } = render();
    const page = await toRole(user);
    expect(page).not.toHaveTextContent(/before it switches/);
    expect(screen.queryByRole("region", { name: "AWS policies for the switch" })).toBeNull();
  });
});

describe("Object storage: permissions", () => {
  it("shows the form read-only, and Save, Test and Remove unavailable, with only bucket:read", async () => {
    stub({ bucket: assumeRole() });
    render(reader);
    const page = await form();
    expect(within(page).getByLabelText(/^Bucket/)).toHaveAttribute("readonly");
    expect(within(page).getByLabelText(/^Region/)).toHaveAttribute("readonly");
    expect(
      within(page).getByRole("combobox", { name: /^Authentication/ }),
    ).toBeDisabled();
    expect(save(page)).toHaveAttribute("aria-disabled", "true");
    expect(
      screen.getByRole("button", { name: "Test connection" }),
    ).toHaveAttribute("aria-disabled", "true");
    expect(
      screen.queryByRole("button", { name: "Remove object storage" }),
    ).toBeNull();
  });

  it("lets bucket:write change it but keeps the test to bucket:test", async () => {
    stub({ bucket: assumeRole() });
    render({ ...writer, permissions: ["bucket:read", "bucket:write"] });
    await form();
    expect(
      screen.getByRole("button", { name: "Test connection" }),
    ).toHaveAttribute("aria-disabled", "true");
    expect(
      screen.getByRole("button", { name: "Remove object storage" }),
    ).not.toHaveAttribute("aria-disabled", "true");
  });
});

describe("Object storage: policies", () => {
  /** The text of the bucket policy's code block alone, not the switches' help text beside it. */
  const bucketPolicy = (policies: HTMLElement) =>
    (
      policies.querySelector('[aria-labelledby="storage-bucket-policy"]')
        ?.textContent ?? ""
    ).replace(/\s+/g, " ");

  it("adds the signed-link age and the source ranges to the displayed bucket policy when asked", async () => {
    stub({ bucket: assumeRole() });
    const { user } = render();
    await form();
    const policies = await screen.findByRole("region", { name: "AWS policies" });
    expect(bucketPolicy(policies)).not.toMatch(/"s3:signatureAge"/);
    expect(bucketPolicy(policies)).not.toMatch(/"aws:SourceIp"/);

    await user.click(
      within(policies).getByRole("switch", { name: "Limit the age of a signed link" }),
    );
    // The default is ten minutes, in the milliseconds the condition key uses.
    await waitFor(() =>
      expect(bucketPolicy(policies)).toMatch(/"s3:signatureAge": 600000/),
    );
    const age = within(policies).getByLabelText(/^Maximum age in seconds/);
    await user.clear(age);
    await user.type(age, "120");
    await waitFor(() =>
      expect(bucketPolicy(policies)).toMatch(/"s3:signatureAge": 120000/),
    );

    await user.click(
      within(policies).getByRole("switch", {
        name: "Limit signed links to network ranges",
      }),
    );
    await user.type(
      within(policies).getByLabelText(/^Network ranges/),
      "203.0.113.0/24, 198.51.100.0/24",
    );
    await waitFor(() =>
      expect(bucketPolicy(policies)).toMatch(/"aws:SourceIp": \[/),
    );
    expect(bucketPolicy(policies)).toContain("203.0.113.0/24");
    expect(bucketPolicy(policies)).toContain("198.51.100.0/24");
    // The rules apply to signed links only, so kurra's own requests keep working.
    expect(bucketPolicy(policies)).toContain("REST-QUERY-STRING");
    // The generated statements stay, and the trust policy is the generated one, untouched.
    expect(bucketPolicy(policies)).toContain("KurraListBucket");
    expect(policies).toHaveTextContent("sts:AssumeRole");
  });

  it("refuses a malformed range and a bad age, and leaves the policy as it was", async () => {
    stub({ bucket: assumeRole() });
    const { user } = render();
    await form();
    const policies = await screen.findByRole("region", { name: "AWS policies" });
    await user.click(
      within(policies).getByRole("switch", {
        name: "Limit signed links to network ranges",
      }),
    );
    const ranges = within(policies).getByLabelText(/^Network ranges/);
    await user.type(ranges, "not-a-range");
    await user.tab();
    expect(
      await within(policies).findByText("Enter ranges such as 203.0.113.0/24."),
    ).toBeInTheDocument();
    expect(bucketPolicy(policies)).not.toMatch(/"aws:SourceIp"/);

    await user.click(
      within(policies).getByRole("switch", { name: "Limit the age of a signed link" }),
    );
    const age = within(policies).getByLabelText(/^Maximum age in seconds/);
    await user.clear(age);
    await user.type(age, "0");
    await user.tab();
    expect(
      await within(policies).findByText("Enter a whole number of seconds, 1 or more."),
    ).toBeInTheDocument();
    expect(bucketPolicy(policies)).not.toMatch(/"s3:signatureAge"/);
  });

  it("makes no request when the conditions change: nothing is saved", async () => {
    const fn = stub({ bucket: assumeRole() });
    const { user } = render();
    await form();
    const policies = await screen.findByRole("region", { name: "AWS policies" });
    await user.click(
      within(policies).getByRole("switch", { name: "Limit the age of a signed link" }),
    );
    expect(bodies(fn, "PUT")).toEqual([]);
    expect(bodies(fn, "POST", "/api/v1/tenants/t1/bucket/test-connection")).toEqual(
      [],
    );
  });
});

describe("Object storage: test connection", () => {
  const ok: BucketConnectionTest = {
    ok: true,
    can_presign: true,
    public_endpoint: {
      status: "signed",
      host: "storage.example.com",
      message:
        "Kurra signed a test URL for storage.example.com but did not fetch it: the network between clients and storage is not something Kurra can judge. Run the curl command from a client network; 200 means clients can download directly from the storage medium.",
      probe_url: "https://storage.example.com/acme-kurra/probe?X-Amz-Signature=abc",
      probe_expires_at: "2026-03-01T10:05:00Z",
      curl_command:
        "curl -sS -o /dev/null -w '%{http_code}\\n' 'https://storage.example.com/acme-kurra/probe?X-Amz-Signature=abc'",
    },
  };

  it("shows the endpoint result and the public endpoint result with its curl command", async () => {
    const fn = stub({ bucket: assumeRole(), test: ok });
    const { user } = render();
    await form();
    await user.click(screen.getByRole("button", { name: "Test connection" }));
    const panel = await screen.findByRole("region", { name: "Test connection" });
    await waitFor(() =>
      expect(panel).toHaveTextContent(
        "Kurra can connect to the configured storage bucket.",
      ),
    );
    expect(panel).toHaveTextContent("Storage endpoint");
    expect(panel).toHaveTextContent("Public endpoint");
    expect(panel).toHaveTextContent("Test link signed");
    expect(panel).toHaveTextContent("Signed links are made for storage.example.com.");
    // The server's sentence is shown as it came.
    expect(panel).toHaveTextContent(ok.public_endpoint.message);
    // The command is there to copy, with the note that its link expires.
    expect(panel).toHaveTextContent(ok.public_endpoint.curl_command!);
    expect(
      within(panel).getByRole("button", { name: /Copy.*curl command/ }),
    ).toBeInTheDocument();
    expect(panel).toHaveTextContent(/expires a few minutes after the test/);
    expect(panel.querySelector('[data-slot="timestamp"]')).not.toBeNull();
    // The test checks what is saved, so it sends no values.
    expect(
      bodies(fn, "POST", "/api/v1/tenants/t1/bucket/test-connection"),
    ).toEqual([null]);
  });

  it("shows both results when the endpoint check fails and the public check wasn't run", async () => {
    stub({
      bucket: assumeRole(),
      test: {
        ok: false,
        reason: "Access denied. The role needs s3:ListBucket on the bucket.",
        can_presign: true,
        public_endpoint: {
          status: "not_checked",
          message: "Not checked: the endpoint check failed first.",
        },
      },
    });
    const { user } = render();
    await form();
    await user.click(screen.getByRole("button", { name: "Test connection" }));
    const panel = await screen.findByRole("region", { name: "Test connection" });
    await waitFor(() =>
      expect(panel).toHaveTextContent("Kurra couldn't reach the bucket."),
    );
    expect(panel).toHaveTextContent(
      "Access denied. The role needs s3:ListBucket on the bucket.",
    );
    expect(panel).toHaveTextContent("Not checked");
    expect(panel).toHaveTextContent("Not checked: the endpoint check failed first.");
    expect(within(panel).queryByRole("button", { name: /Copy/ })).toBeNull();
  });

  it("names a link that could not be signed with the server's explanation", async () => {
    stub({
      bucket: assumeRole(),
      test: {
        ok: true,
        can_presign: true,
        public_endpoint: {
          status: "error",
          message: "The check failed: presign failed.",
        },
      },
    });
    const { user } = render();
    await form();
    await user.click(screen.getByRole("button", { name: "Test connection" }));
    const panel = await screen.findByRole("region", { name: "Test connection" });
    await waitFor(() => expect(panel).toHaveTextContent("Check failed"));
    expect(panel).toHaveTextContent("The check failed: presign failed.");
    expect(within(panel).queryByRole("button", { name: /Copy/ })).toBeNull();
  });

  it("says the test itself failed", async () => {
    stub({ bucket: assumeRole(), testStatus: 500 });
    const { user } = render();
    await form();
    await user.click(screen.getByRole("button", { name: "Test connection" }));
    expect(await screen.findByText(/Couldn't run the test\./)).toBeInTheDocument();
  });
});

describe("Object storage: remove", () => {
  it("removes it after a confirmation and goes back to the blank state", async () => {
    const fn = stub({ bucket: assumeRole() });
    const { user } = render();
    await form();
    await user.click(
      screen.getByRole("button", { name: "Remove object storage" }),
    );
    const dialog = await screen.findByRole("alertdialog");
    expect(dialog).toHaveTextContent("Kurra doesn't delete anything in the bucket.");
    await user.click(
      within(dialog).getByRole("button", { name: "Remove object storage" }),
    );
    await waitFor(() => expect(bodies(fn, "DELETE")).toHaveLength(1));
    expect(await screen.findByText("Removed object storage")).toBeInTheDocument();
    expect(
      await screen.findByText("No object storage is configured"),
    ).toBeInTheDocument();
  });

  it("shows the server's refusal and keeps the dialog open", async () => {
    stub({
      bucket: assumeRole(),
      deleteError: () =>
        failure(409, "conflict", "the tenant has stored content"),
    });
    const { user } = render();
    await form();
    await user.click(
      screen.getByRole("button", { name: "Remove object storage" }),
    );
    const dialog = await screen.findByRole("alertdialog");
    await user.click(
      within(dialog).getByRole("button", { name: "Remove object storage" }),
    );
    expect(
      await within(dialog).findByText(/Couldn't remove object storage\./),
    ).toBeInTheDocument();
  });
});

describe("Object storage: pseudo-locale", () => {
  // Server sentences, the example policies and fixture names are not copy.
  const allow: (string | RegExp)[] = [
    "platform-team",
    "acme-kurra",
    "AKIAEXAMPLE",
    "eu-west-1",
    "us-east-1",
    "S3",
    "AWS",
    "IAM",
    /^arn:aws:iam::/,
    /^curl /,
    /^sts:/,
    /^\{|^\}|^"/,
    "Copy",
    "Wrap lines",
    "Wrap",
    "More actions",
    /^Copy /,
    /^Information:?$|^Warning:?$|^Error:?$/,
  ];

  it("has no untranslated text in the form, the notices and the policies", async () => {
    stub({ bucket: assumeRole() });
    const { container } = render(writer, "en-XA");
    await screen.findByRole("heading", { level: 1 });
    await screen.findByRole("region", { name: /./, hidden: false });
    await waitFor(() =>
      expect(container.querySelector('[data-slot="storage-policies"]')).not.toBeNull(),
    );
    const left = untranslatedText(container, { allow }).filter(
      (text) =>
        // The generated policy documents and the server's own example are code, not copy.
        !/^(Version|Statement|Effect|Principal|Action|Resource|Sid|AWS|Allow|Condition|2012-10-17|Kurra)/.test(
          text,
        ),
    );
    expect(left).toEqual([]);
  });

  it("has no untranslated text in the Google Cloud setup", async () => {
    stub({ bucket: gcpBucket() });
    const { container } = render(writer, "en-XA");
    await waitFor(() =>
      expect(container.querySelector('[data-slot="storage-gcp-setup"]')).not.toBeNull(),
    );
    const left = untranslatedText(container, { allow }).filter(
      // The gcloud commands and the service account are code, not copy.
      (text) => !/gcloud|gserviceaccount|^printf /.test(text),
    );
    expect(left).toEqual([]);
  });

  it("has no untranslated text in the switch to a role", async () => {
    stub({ bucket: staticKeys({ has_content: true }) });
    const { container, user } = render(writer, "en-XA");
    await waitFor(() =>
      expect(container.querySelector('form[data-variant="page"]')).not.toBeNull(),
    );
    await user.click(screen.getByRole("combobox"));
    // The first option is the role.
    await user.click((await screen.findAllByRole("option"))[0]!);
    await waitFor(() =>
      expect(container.querySelector('[data-slot="storage-switch"]')).not.toBeNull(),
    );
    expect(untranslatedText(container, { allow })).toEqual([]);
  });

  it("has no untranslated text in the blank state or the read-only state", async () => {
    stub({ bucket: null });
    const { container, unmount } = render(reader, "en-XA");
    await waitFor(() =>
      expect(container.querySelector('form[data-variant="page"]')).not.toBeNull(),
    );
    expect(untranslatedText(container, { allow })).toEqual([]);
    unmount();
    stub({ bucket: null });
    const second = render(nobody, "en-XA");
    await waitFor(() =>
      expect(second.container.querySelector("[data-slot=empty-state]")).not.toBeNull(),
    );
    expect(untranslatedText(second.container, { allow })).toEqual([]);
  });

  it("has no untranslated text in the test result, the conditions and the remove dialog", async () => {
    stub({
      bucket: assumeRole(),
      test: {
        ok: false,
        reason: "server sentence",
        can_presign: false,
        public_endpoint: {
          status: "cannot_presign",
          message: "server message",
          host: "h.example",
        },
      },
    });
    const { container, user } = render(writer, "en-XA");
    await waitFor(() =>
      expect(container.querySelector('[data-slot="storage-test"]')).not.toBeNull(),
    );
    const testPanel = container.querySelector('[data-slot="storage-test"]')!;
    await user.click(within(testPanel as HTMLElement).getByRole("button"));
    await waitFor(() => expect(testPanel.textContent).toMatch(/server message/));
    const policies = container.querySelector<HTMLElement>('[data-slot="storage-policies"]')!;
    for (const toggle of within(policies).getAllByRole("switch"))
      await user.click(toggle);
    expect(
      untranslatedText(testPanel, {
        allow: [...allow, "server sentence", "server message", /h\.example/],
      }),
    ).toEqual([]);
    const conditions = policies.querySelector("#storage-conditions")!.parentElement!;
    expect(untranslatedText(conditions, { allow })).toEqual([]);
  });
});
