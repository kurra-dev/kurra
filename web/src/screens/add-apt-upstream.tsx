import { useState } from "react";
import { useNavigate } from "@tanstack/react-router";
import { toast } from "sonner";

import { useAuth } from "@/lib/auth";
import { useCreateAptUpstream } from "@/lib/queries/apt-upstreams";
import { APIError } from "@/lib/api";
import { PageHeader } from "@/components/page-header";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { Alert, AlertDescription } from "@/components/ui/alert";

// Mirrors add-upstream.tsx's shape, but for apt's own Store/fields —
// slug (a per-tenant path segment, GET /apt/{slug}/...) and upstream_base
// (the real repo base URL) instead of OCI's hostname/upstream_host. See
// createAptUpstreamHandler's doc for the exact validation this mirrors
// client-side (still enforced server-side regardless).
export function AddAptUpstream() {
  const { me } = useAuth();
  const navigate = useNavigate();
  const createUpstream = useCreateAptUpstream(me.tenant.id);

  const [name, setName] = useState("");
  const [slug, setSlug] = useState("");
  const [upstreamBase, setUpstreamBase] = useState("");
  const [error, setError] = useState<string | null>(null);

  const slugInvalid = slug !== "" && !/^[A-Za-z0-9_.-]+$/.test(slug);
  const upstreamBaseInvalid =
    upstreamBase !== "" && !/^https?:\/\/[^@]+$/.test(upstreamBase);

  function handleSubmit(e: React.FormEvent) {
    e.preventDefault();
    setError(null);
    if (!name || !slug || !upstreamBase) {
      setError("Name, slug, and upstream base are all required.");
      return;
    }
    if (slugInvalid) {
      setError(
        "Slug must be a single URL path segment — letters, digits, -, _, . only, no whitespace or /.",
      );
      return;
    }
    if (upstreamBaseInvalid) {
      setError(
        "Upstream base must be an absolute http(s) URL with no embedded username/password.",
      );
      return;
    }
    createUpstream.mutate(
      { name, slug, upstream_base: upstreamBase },
      {
        onSuccess: () => {
          toast.success(`Added apt upstream ${name}`);
          navigate({ to: "/registry/upstreams" });
        },
        onError: (err) => {
          setError(
            err instanceof APIError ? err.message : "Couldn't add upstream.",
          );
        },
      },
    );
  }

  return (
    <div>
      <PageHeader
        level="panel"
        title="Upstreams / Add apt upstream"
        subtitle="Point this tenant's cache at a Debian/Ubuntu-style apt repository."
      />

      <form onSubmit={handleSubmit} className="max-w-md space-y-5" noValidate>
        {error && (
          <Alert variant="destructive">
            <AlertDescription role="alert">{error}</AlertDescription>
          </Alert>
        )}

        <div className="space-y-1.5">
          <Label htmlFor="apt-name">
            Name <span className="font-normal text-text-muted">Required</span>
          </Label>
          <Input
            id="apt-name"
            value={name}
            onChange={(e) => setName(e.target.value)}
            placeholder="e.g. Debian bookworm"
          />
        </div>

        <div className="space-y-1.5">
          <Label htmlFor="apt-slug">
            Slug <span className="font-normal text-text-muted">Required</span>
          </Label>
          <Input
            id="apt-slug"
            value={slug}
            onChange={(e) => setSlug(e.target.value)}
            placeholder="e.g. debian"
            aria-invalid={slugInvalid}
            aria-describedby="apt-slug-hint"
          />
          <p id="apt-slug-hint" className="text-xs text-text-muted">
            The path segment clients use — GET /apt/{slug || "<slug>"}/... .
            Unique within this tenant, not global.
          </p>
        </div>

        <div className="space-y-1.5">
          <Label htmlFor="apt-upstream-base">
            Upstream base{" "}
            <span className="font-normal text-text-muted">Required</span>
          </Label>
          <Input
            id="apt-upstream-base"
            value={upstreamBase}
            onChange={(e) => setUpstreamBase(e.target.value)}
            placeholder="e.g. https://deb.debian.org/debian"
            aria-invalid={upstreamBaseInvalid}
            aria-describedby="apt-upstream-base-hint"
          />
          <p id="apt-upstream-base-hint" className="text-xs text-text-muted">
            The real repository this upstream mirrors.
          </p>
        </div>

        <p className="text-xs text-text-muted">
          Need auth against this repository? Add a credential for it from
          Credentials once this upstream exists.
        </p>

        <div className="flex gap-2.5 pt-1">
          <Button type="submit" disabled={createUpstream.isPending}>
            {createUpstream.isPending ? "Adding…" : "Add apt upstream"}
          </Button>
          <Button
            type="button"
            variant="outline"
            onClick={() => navigate({ to: "/registry/upstreams" })}
          >
            Cancel
          </Button>
        </div>
      </form>
    </div>
  );
}
