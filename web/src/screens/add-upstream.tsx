import { useState } from "react";
import { useNavigate } from "@tanstack/react-router";
import { toast } from "sonner";

import { useAuth } from "@/lib/auth";
import { useCreateUpstream } from "@/lib/queries/upstreams";
import { APIError } from "@/lib/api";
import type { OCIEcosystem } from "@/lib/types";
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

// Ecosystem is limited to docker/helm — the only two createUpstreamHandler
// accepts (hostname-dispatched mirrors; every other ecosystem has one
// fixed public upstream, configured via Credentials instead). See
// admin.go's createUpstreamHandler doc.
export function AddUpstream() {
  const { me } = useAuth();
  const navigate = useNavigate();
  const createUpstream = useCreateUpstream(me.tenant.id);

  const [ecosystem, setEcosystem] = useState<OCIEcosystem>("docker");
  const [name, setName] = useState("");
  const [hostname, setHostname] = useState("");
  const [upstreamHost, setUpstreamHost] = useState("");
  const [error, setError] = useState<string | null>(null);

  const hostnameInvalid = hostname !== "" && /[\s/:@]/.test(hostname);

  function handleSubmit(e: React.FormEvent) {
    e.preventDefault();
    setError(null);
    if (!name || !hostname || !upstreamHost) {
      setError("Name, hostname, and upstream host are all required.");
      return;
    }
    if (hostnameInvalid) {
      setError(
        "Hostname must not contain whitespace or a scheme/path — just the bare host clients connect to.",
      );
      return;
    }
    createUpstream.mutate(
      { name, hostname, upstream_host: upstreamHost, ecosystem },
      {
        onSuccess: () => {
          toast.success(`Added upstream ${hostname}`);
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
        title="Upstreams / Add"
        subtitle="Point this tenant's cache at a Docker or Helm registry."
      />

      <form onSubmit={handleSubmit} className="max-w-md space-y-5" noValidate>
        {error && (
          <Alert variant="destructive">
            <AlertDescription role="alert">{error}</AlertDescription>
          </Alert>
        )}

        <div className="space-y-1.5">
          <Label htmlFor="eco">
            Ecosystem{" "}
            <span className="font-normal text-text-muted">Required</span>
          </Label>
          <Select
            value={ecosystem}
            onValueChange={(v) => setEcosystem(v as OCIEcosystem)}
          >
            <SelectTrigger id="eco">
              <SelectValue />
            </SelectTrigger>
            <SelectContent>
              <SelectItem value="docker">Docker / OCI</SelectItem>
              <SelectItem value="helm">Helm</SelectItem>
            </SelectContent>
          </Select>
        </div>

        <div className="space-y-1.5">
          <Label htmlFor="name">
            Name <span className="font-normal text-text-muted">Required</span>
          </Label>
          <Input
            id="name"
            value={name}
            onChange={(e) => setName(e.target.value)}
            placeholder="e.g. Public Docker Hub"
          />
        </div>

        <div className="space-y-1.5">
          <Label htmlFor="hostname">
            Hostname{" "}
            <span className="font-normal text-text-muted">Required</span>
          </Label>
          <Input
            id="hostname"
            value={hostname}
            onChange={(e) => setHostname(e.target.value)}
            placeholder="e.g. mirror.acme.internal"
            aria-invalid={hostnameInvalid}
            aria-describedby="hostname-hint"
          />
          <p id="hostname-hint" className="text-xs text-text-muted">
            The bare hostname clients connect to — no scheme, no path. Must be
            unique across this tenant.
          </p>
        </div>

        <div className="space-y-1.5">
          <Label htmlFor="upstream-host">
            Upstream host{" "}
            <span className="font-normal text-text-muted">Required</span>
          </Label>
          <Input
            id="upstream-host"
            value={upstreamHost}
            onChange={(e) => setUpstreamHost(e.target.value)}
            placeholder="e.g. registry-1.docker.io"
            aria-describedby="upstream-host-hint"
          />
          <p id="upstream-host-hint" className="text-xs text-text-muted">
            The real registry this hostname mirrors.
          </p>
        </div>

        <p className="text-xs text-text-muted">
          Need auth against this registry? Add a credential for it from
          Credentials once this upstream exists.
        </p>

        <div className="flex gap-2.5 pt-1">
          <Button type="submit" disabled={createUpstream.isPending}>
            {createUpstream.isPending ? "Adding…" : "Add upstream"}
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
