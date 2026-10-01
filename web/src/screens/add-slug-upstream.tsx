import { useState } from "react";
import { useNavigate } from "@tanstack/react-router";
import { toast } from "sonner";

import { useAuth } from "@/lib/auth";
import { useCreateSlugUpstream } from "@/lib/queries/slug-upstreams";
import { APIError } from "@/lib/api";
import type { KindedSlugEcosystem, SlugUpstreamKind } from "@/lib/types";
import { PageHeader } from "@/components/page-header";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import {
  Select,
  SelectTrigger,
  SelectValue,
  SelectContent,
  SelectItem,
} from "@/components/ui/select";
import { Alert, AlertDescription } from "@/components/ui/alert";

const COPY: Record<
  KindedSlugEcosystem,
  { label: string; subtitle: string; namePlaceholder: string; slugPlaceholder: string; basePlaceholder: string }
> = {
  composer: {
    label: "Composer",
    subtitle: "Point this tenant's cache at a Composer (Packagist-style) repository.",
    namePlaceholder: "e.g. Packagist",
    slugPlaceholder: "e.g. packagist",
    basePlaceholder: "e.g. https://repo.packagist.org",
  },
  rpm: {
    label: "RPM",
    subtitle: "Point this tenant's cache at an RPM/yum repository.",
    namePlaceholder: "e.g. EPEL 9",
    slugPlaceholder: "e.g. epel",
    basePlaceholder:
      "e.g. https://download.fedoraproject.org/pub/epel/9/Everything/x86_64",
  },
};

// Only ever sent for kind "published": the backend requires a valid
// upstream_base on every row but never reads it for that kind.
const PUBLISHED_PLACEHOLDER_BASE = "https://example.com";

// Composer/RPM counterpart of add-apt-upstream.tsx, plus a mirror/published
// kind. Validation mirrors createComposerUpstreamHandler /
// createRPMUpstreamHandler; the server still enforces it regardless.
export function AddSlugUpstream({ ecosystem }: { ecosystem: KindedSlugEcosystem }) {
  const copy = COPY[ecosystem];
  const { me } = useAuth();
  const navigate = useNavigate();
  const createUpstream = useCreateSlugUpstream(ecosystem, me.tenant.id);

  const [name, setName] = useState("");
  const [slug, setSlug] = useState("");
  const [kind, setKind] = useState<SlugUpstreamKind>("mirror");
  const [upstreamBase, setUpstreamBase] = useState("");
  const [error, setError] = useState<string | null>(null);

  const isMirror = kind === "mirror";
  const slugInvalid =
    slug !== "" && (!/^[A-Za-z0-9_.-]{1,200}$/.test(slug) || slug === "." || slug === "..");
  const upstreamBaseInvalid =
    isMirror && upstreamBase !== "" && !/^https?:\/\/[^@]+$/.test(upstreamBase);

  function handleSubmit(e: React.FormEvent) {
    e.preventDefault();
    setError(null);
    if (!name || !slug || (isMirror && !upstreamBase)) {
      setError(
        isMirror
          ? "Name, slug, and upstream base are all required."
          : "Name and slug are required.",
      );
      return;
    }
    if (slugInvalid) {
      setError(
        "Slug must be a single URL path segment of up to 200 characters: letters, digits, -, _, . only, no whitespace or /.",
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
      {
        name,
        slug,
        kind,
        upstream_base: isMirror ? upstreamBase : PUBLISHED_PLACEHOLDER_BASE,
      },
      {
        onSuccess: () => {
          toast.success(`Added ${copy.label} upstream ${name}`);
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

  const id = ecosystem;
  return (
    <div>
      <PageHeader
        level="panel"
        title={`Upstreams / Add ${copy.label} Upstream`}
        subtitle={copy.subtitle}
      />

      <form onSubmit={handleSubmit} className="max-w-md space-y-5" noValidate>
        {error && (
          <Alert variant="destructive">
            <AlertDescription role="alert">{error}</AlertDescription>
          </Alert>
        )}

        <div className="space-y-1.5">
          <Label htmlFor={`${id}-name`}>
            Name <span className="font-normal text-text-muted">Required</span>
          </Label>
          <Input
            id={`${id}-name`}
            value={name}
            onChange={(e) => setName(e.target.value)}
            placeholder={copy.namePlaceholder}
          />
        </div>

        <div className="space-y-1.5">
          <Label htmlFor={`${id}-slug`}>
            Slug <span className="font-normal text-text-muted">Required</span>
          </Label>
          <Input
            id={`${id}-slug`}
            value={slug}
            onChange={(e) => setSlug(e.target.value)}
            placeholder={copy.slugPlaceholder}
            aria-invalid={slugInvalid}
            aria-describedby={`${id}-slug-hint`}
          />
          <p id={`${id}-slug-hint`} className="text-xs text-text-muted">
            The path segment clients use: GET /{ecosystem}/{slug || "<slug>"}/... .
            Unique within this tenant, not global.
          </p>
        </div>

        <div className="space-y-1.5">
          <Label htmlFor={`${id}-kind`}>Kind</Label>
          <Select value={kind} onValueChange={(v) => setKind(v as SlugUpstreamKind)}>
            <SelectTrigger id={`${id}-kind`}>
              <SelectValue />
            </SelectTrigger>
            <SelectContent>
              <SelectItem value="mirror">mirror</SelectItem>
              <SelectItem value="published">published</SelectItem>
            </SelectContent>
          </Select>
          <p className="text-xs text-text-muted">
            {isMirror
              ? "Mirror pulls through and caches an existing repository."
              : "Published is a self-hosted repository you upload packages into (requires the private-registry entitlement)."}
          </p>
        </div>

        {isMirror && (
          <div className="space-y-1.5">
            <Label htmlFor={`${id}-upstream-base`}>
              Upstream base{" "}
              <span className="font-normal text-text-muted">Required</span>
            </Label>
            <Input
              id={`${id}-upstream-base`}
              value={upstreamBase}
              onChange={(e) => setUpstreamBase(e.target.value)}
              placeholder={copy.basePlaceholder}
              aria-invalid={upstreamBaseInvalid}
              aria-describedby={`${id}-upstream-base-hint`}
            />
            <p id={`${id}-upstream-base-hint`} className="text-xs text-text-muted">
              The real repository this upstream mirrors.
            </p>
          </div>
        )}

        <p className="text-xs text-text-muted">
          Need auth against this repository? Add a credential for it from
          Credentials once this upstream exists.
        </p>

        <div className="flex gap-2.5 pt-1">
          <Button type="submit" disabled={createUpstream.isPending}>
            {createUpstream.isPending ? "Adding…" : `Add ${copy.label} Upstream`}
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
