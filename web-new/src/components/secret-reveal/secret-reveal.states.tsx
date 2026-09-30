import { useState } from "react";

import { Button } from "@/components/button";
import { Chip } from "@/components/chip-scoped-label";
import { DialogSurface } from "@/components/dialog";
import { toast } from "@/components/toast";
import { defineStates } from "@/gallery/types";

import { SecretRevealDialog, SecretRevealStep } from "./index";
import type { SecretRevealDismissGuard, SecretSnippet } from "./index";

const SECRET = "kur_9f2c7Qm3vT1xLd0aZbN8pYc2WkE5hRfUj4Gs";
const HOST = "kurra.example.com";

export const snippets: SecretSnippet[] = [
  {
    ecosystem: "npm",
    label: "npm",
    language: "ini",
    code: `# .npmrc\nregistry=https://${HOST}/npm/\n//${HOST}/npm/:_authToken=\${KURRA_TOKEN}`,
  },
  {
    ecosystem: "pypi",
    label: "PyPI",
    language: "shell",
    code: `# pip.conf and ~/.netrc\npip config set global.index-url https://${HOST}/pypi/simple/\necho "machine ${HOST} login __token__ password $KURRA_TOKEN" >> ~/.netrc`,
  },
  {
    ecosystem: "go",
    label: "Go",
    language: "shell",
    code: `# Go needs HTTPS to send credentials\ngo env -w GOPROXY=https://${HOST}/go,direct\necho "machine ${HOST} login token password $KURRA_TOKEN" >> ~/.netrc`,
  },
  {
    ecosystem: "cargo",
    label: "Cargo",
    language: "toml",
    code: `# .cargo/config.toml\n[registries.kurra]\nindex = "sparse+https://${HOST}/cargo/"\ncredential-provider = "cargo:token"\n# then export CARGO_REGISTRIES_KURRA_TOKEN=$KURRA_TOKEN`,
  },
  {
    ecosystem: "oci",
    label: "OCI (Docker)",
    language: "shell",
    code: `# OCI (Docker)\necho "$KURRA_TOKEN" | docker login ${HOST} -u token --password-stdin\ndocker pull ${HOST}/library/nginx:1.27`,
  },
  {
    ecosystem: "terraform",
    label: "Terraform",
    language: "shell",
    code: `# Terraform\nterraform login ${HOST}`,
  },
];

export const seven: SecretSnippet[] = [
  ...snippets,
  {
    ecosystem: "nuget",
    label: "NuGet",
    language: "shell",
    code: `dotnet nuget add source https://${HOST}/nuget/v3/index.json -n kurra -u token -p $KURRA_TOKEN --store-password-in-clear-text`,
  },
];

const noop = () => undefined;
const guard: SecretRevealDismissGuard = { register: () => noop };

export const tenant = (
  <>
    Tenant <Chip mono>platform-team</Chip>
  </>
);
export const meta = {
  name: "ci-platform",
  scope: "packages:read",
  expiry: "Expires in 90 days",
};

// Scaffold of the specimen cell: the dialog is drawn in flow and centered (`.x-composite-set .x-composite-dlg`).
export function Static({
  kind = "token",
  ...props
}: Partial<Parameters<typeof SecretRevealStep>[0]>) {
  return (
    <DialogSurface
      size="lg"
      className="mx-auto max-h-none [&_[data-slot=dialog-body]]:overflow-visible"
      aria-label="Token created"
    >
      <SecretRevealStep
        kind="token"
        title="Token created"
        secret={SECRET}
        prefix="kur_9f2c"
        tenant={tenant}
        meta={meta}
        snippets={seven}
        onDone={noop}
        onCleared={noop}
        dismissGuard={guard}
        {...({ kind, ...props } as object)}
      />
    </DialogSurface>
  );
}

// A caller flow: the secret lives in caller state and is dropped on onCleared (OSR-07).
function Live({ kind }: { kind: "token" | "signing-key" }) {
  const [secret, setSecret] = useState<string | null>(null);
  const [done, setDone] = useState(0);
  return (
    <div className="grid justify-items-start gap-2">
      <Button onClick={() => setSecret(SECRET)}>Create token</Button>
      <span data-probe="done">{`done ${done}`}</span>
      {secret ? (
        kind === "token" ? (
          <SecretRevealDialog
            defaultOpen
            kind="token"
            title="Token created"
            secret={secret}
            prefix="kur_9f2c"
            tenant={tenant}
            meta={meta}
            snippets={seven}
            onDone={() => {
              setDone((n) => n + 1);
              toast.success("Created token ci-platform");
            }}
            onCleared={() => setSecret(null)}
          />
        ) : (
          <SecretRevealDialog
            defaultOpen
            kind="signing-key"
            title="Signing key created"
            secret={secret}
            prefix="kur_9f2c"
            tenant={tenant}
            meta={meta}
            onDownload={noop}
            onDone={() => {
              setDone((n) => n + 1);
              toast.success("Created token ci-platform");
            }}
            onCleared={() => setSecret(null)}
          />
        )
      ) : null}
    </div>
  );
}

// Scaffold of the specimen's list row: prefix, scope, last used and expiry only (OSR-01, G-56).
function LaterView() {
  return (
    <div className="grid w-full min-w-0 gap-2 rounded-panel border border-border-default bg-bg-surface p-4">
      <div className="flex min-w-0 flex-wrap items-center gap-2">
        <span className="font-mono tabular-nums">kur_9f2c</span>
        <Chip mono>packages:read</Chip>
        <Chip>Last used 2h ago</Chip>
        <Chip>Expires in 90 days</Chip>
      </div>
      <span className="text-small text-fg-muted">
        The full value is never shown again. Create a new token to rotate.
      </span>
    </div>
  );
}

const MASK = ["svg.lucide"];

export const states = defineStates([
  {
    id: "interactive",
    label: "interactive: Reveal, Copy, tabs, acknowledgment",
    render: () => <Static />,
    widths: [360, 840, 1280],
    mask: MASK,
    knownSpecDefect: {
      pixels: 191_500,
      pixelsByCase: {
        light: { 360: 145_700, 840: 152_100, 1280: 182_700 },
        dark: { 360: 162_700, 840: 160_800, 1280: 191_500 },
      },
      allowSizeMismatch: true,
      specSelector: "#c-secret-reveal .x-composite-dlg",
      reason:
        "The specimen draws its own dialog frame (16px header, body and footer padding), alert (13px, 8px 12px), tabs (36px, teal active text), code pane (no header, 160px cap) and Reveal-then-Copy order. The real dialog pads 24px, InlineAlert is 14px, the real Tabs bar is 40px, CodeBlock has a labelled header, and the contract puts Copy before Reveal (Q5). Every row below shifts, so the box is 628px against 562px and the diff counts the whole dialog. The clipboard line follows the contract string, not the specimen's 'token'.",
    },
  },
  {
    id: "later-view",
    label: "later view (list row): prefix, scope, last used, expiry only",
    render: () => <LaterView />,
    widths: [360, 840, 1280],
    mask: MASK,
  },
  {
    id: "seven-snippets",
    label: "seven snippets: six tabs and More",
    visual: false,
    render: () => <Static snippets={seven} />,
  },
  {
    id: "upstream-credential",
    label: "upstream credential without a secret",
    visual: false,
    render: () => (
      <Static
        kind="upstream-credential"
        title="Credential stored"
        secret={undefined}
        snippets={undefined}
      />
    ),
  },
  {
    id: "signing-key",
    label: "signing key with download",
    visual: false,
    render: () => (
      <Static kind="signing-key" onDownload={noop} snippets={undefined} />
    ),
  },
  {
    id: "live",
    label: "live: create token flow",
    visual: false,
    render: () => <Live kind="token" />,
  },
  {
    id: "live-signing-key",
    label: "live: signing key flow",
    visual: false,
    render: () => <Live kind="signing-key" />,
  },
]);
