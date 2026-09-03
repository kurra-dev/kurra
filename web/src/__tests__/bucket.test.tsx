import { describe, expect, it, vi, afterEach } from "vitest";
import { screen, waitFor } from "@testing-library/react";

import { BucketScreen } from "@/screens/bucket";
import { renderWithProviders } from "@/test/render";

// Regression coverage for a real transparency gap: nothing surfaced the
// deployment's own default blob store to the console before — only a
// startup log line — so once dev-up started using minio instead of
// localfs (see deploy/docker-compose.dev.yml), an admin looking at the
// Bucket screen had no way to tell it had actually happened.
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

  it("shows local filesystem, with no bucket/endpoint/region fields, when storage is local", async () => {
    stubFetch(404, { kind: "local" });

    renderWithProviders(<BucketScreen />);

    await waitFor(() => {
      expect(screen.getByText("Local filesystem")).toBeInTheDocument();
    });
    // "Bucket"/"Region" also appear as the form's own field labels — the
    // s3-only fields render only inside the default-storage info card,
    // which local storage has nothing to put there but "Kind".
    expect(screen.queryByText("kurra-dev")).not.toBeInTheDocument();
    expect(screen.queryByText("Amazon S3 (no custom endpoint)")).not.toBeInTheDocument();
  });
});
