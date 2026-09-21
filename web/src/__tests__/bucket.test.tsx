import { describe, expect, it, vi, afterEach } from "vitest";
import { screen, waitFor, fireEvent } from "@testing-library/react";

import { BucketScreen } from "@/screens/bucket";
import { renderWithProviders } from "@/test/render";

const toast = vi.hoisted(() => ({ success: vi.fn(), error: vi.fn() }));
vi.mock("sonner", () => ({ toast }));

// Regression coverage for a real transparency gap: nothing surfaced the
// deployment's own default blob store to the console before — only a
// startup log line — so an admin looking at the Bucket screen had no way
// to tell which bucket/endpoint (see deploy/docker-compose.dev.yml) was
// actually in use.
function stubFetch(bucketStatus: number, defaultStorage: unknown) {
  vi.stubGlobal(
    "fetch",
    vi.fn().mockImplementation((input: string | URL) => {
      const url = String(input);
      if (url.includes("/api/v1/storage")) {
        return Promise.resolve(
          new Response(JSON.stringify(defaultStorage), {
            status: 200,
            headers: { "content-type": "application/json" },
          }),
        );
      }
      // GET .../bucket — not_found (no tenant bucket configured) unless
      // a real status is asked for.
      const body =
        bucketStatus === 404
          ? { error: { code: "not_found", message: "bucket not configured" } }
          : {};
      return Promise.resolve(
        new Response(JSON.stringify(body), {
          status: bucketStatus,
          headers: { "content-type": "application/json" },
        }),
      );
    }),
  );
}

describe("BucketScreen", () => {
  afterEach(() => {
    vi.unstubAllGlobals();
    toast.success.mockClear();
    toast.error.mockClear();
  });

  it("shows the real S3-compatible default store — bucket, endpoint, region — when no tenant bucket is configured", async () => {
    stubFetch(404, {
      kind: "s3",
      bucket: "kurra-dev",
      endpoint: "http://host.docker.internal:9000",
      region: "us-east-1",
    });

    renderWithProviders(<BucketScreen />);

    await waitFor(() => {
      expect(screen.getByText("S3-compatible")).toBeInTheDocument();
    });
    expect(screen.getByText("kurra-dev")).toBeInTheDocument();
    expect(
      screen.getByText("http://host.docker.internal:9000"),
    ).toBeInTheDocument();
    expect(screen.getByText("us-east-1")).toBeInTheDocument();
  });

  const configuredBucket = {
    tenant_id: "t1",
    bucket: "acme-kurra-cache",
    region: "us-west-2",
    auth_mode: "assume_role",
    role_arn: "arn:aws:iam::123456789012:role/kurra-cache",
    external_id: "cg_ext_abc123",
    created_at: "2026-01-01T00:00:00Z",
    trust_policy: "{}",
    bucket_policy: "{}",
  };

  function stubConfiguredBucket(testConnectionBody: unknown) {
    vi.stubGlobal(
      "fetch",
      vi.fn().mockImplementation((input: string | URL, init?: RequestInit) => {
        const url = String(input);
        if (url.includes("/bucket/test-connection")) {
          expect(init?.method).toBe("POST");
          return Promise.resolve(
            new Response(JSON.stringify(testConnectionBody), {
              status: 200,
              headers: { "content-type": "application/json" },
            }),
          );
        }
        // GET .../bucket — already configured.
        return Promise.resolve(
          new Response(JSON.stringify(configuredBucket), {
            status: 200,
            headers: { "content-type": "application/json" },
          }),
        );
      }),
    );
  }

  it("shows a real Configured badge (not a fabricated live-connectivity claim) once a bucket is saved", async () => {
    stubConfiguredBucket({ ok: true });
    renderWithProviders(<BucketScreen />);

    await waitFor(() => {
      expect(screen.getByText("Configured")).toBeInTheDocument();
    });
    expect(
      screen.getByRole("button", { name: "Test connection" }),
    ).toBeInTheDocument();
    // assume_role mode: the trust/bucket policy documents render.
    await waitFor(() => {
      expect(screen.getByText("Trust policy")).toBeInTheDocument();
    });
  });

  it("a static-auth bucket shows the endpoint/access-key fields, not the IAM role field or trust/bucket policy panels", async () => {
    vi.stubGlobal(
      "fetch",
      vi.fn().mockImplementation(() =>
        Promise.resolve(
          new Response(
            JSON.stringify({
              tenant_id: "t1",
              bucket: "acme-cache",
              region: "us-east-1",
              auth_mode: "static",
              endpoint: "http://minio.internal:9000",
              force_path_style: true,
              access_key_id: "AKIAEXAMPLE",
              created_at: "2026-01-01T00:00:00Z",
            }),
            { status: 200, headers: { "content-type": "application/json" } },
          ),
        ),
      ),
    );
    renderWithProviders(<BucketScreen />);

    await screen.findByDisplayValue("http://minio.internal:9000");
    expect(screen.getByDisplayValue("AKIAEXAMPLE")).toBeInTheDocument();
    expect(screen.queryByLabelText(/IAM role ARN/)).not.toBeInTheDocument();
    expect(screen.queryByText("Trust policy")).not.toBeInTheDocument();
  });

  it("Test connection reports a real success", async () => {
    stubConfiguredBucket({ ok: true });
    renderWithProviders(<BucketScreen />);

    const button = await screen.findByRole("button", { name: "Test connection" });
    fireEvent.click(button);

    await waitFor(() => {
      expect(toast.success).toHaveBeenCalledWith("Connection succeeded");
    });
  });

  it("Test connection reports a real failure with the underlying reason, not a generic error", async () => {
    stubConfiguredBucket({ ok: false, reason: "AccessDenied: not authorized to perform sts:AssumeRole" });
    renderWithProviders(<BucketScreen />);

    const button = await screen.findByRole("button", { name: "Test connection" });
    fireEvent.click(button);

    await waitFor(() => {
      expect(toast.error).toHaveBeenCalledWith(
        "Connection failed: AccessDenied: not authorized to perform sts:AssumeRole",
      );
    });
  });
});
