import { useEffect, useState, type ReactNode } from "react";

import { Chip } from "@/components/chip-scoped-label";
import { defineStates } from "@/gallery/types";

import {
  FirstRunEmpty,
  type FirstRunClient,
  type FirstRunEmptyProps,
  type FirstRunProgress,
} from "./index";

const WIDTHS = [360, 840, 1280];
// The specimen draws glyphs with its stand-in sprite (see icon.states.tsx).
const MASK = ["svg.lucide"];
const HOST = "https://kurra.example.com";

const cmd = (...lines: string[]) => lines.join("\n");

// The console's supported ecosystems in display order (the first six show, the rest sit under More).
export const CLIENTS: readonly FirstRunClient[] = [
  {
    ecosystem: "npm",
    label: "npm",
    language: "shell",
    command: cmd(
      `npm config set registry ${HOST}/npm/`,
      `npm config set //kurra.example.com/npm/:_authToken "$KURRA_TOKEN"`,
      "npm install lodash-es",
    ),
  },
  {
    ecosystem: "pypi",
    label: "PyPI",
    language: "shell",
    command: cmd(
      `pip config set global.index-url ${HOST}/pypi/simple/`,
      "pip install requests",
    ),
  },
  {
    ecosystem: "go",
    label: "Go",
    language: "shell",
    command: cmd(
      `go env -w GOPROXY=${HOST}/go,direct`,
      "go get github.com/google/uuid@latest",
    ),
  },
  {
    ecosystem: "cargo",
    label: "Cargo",
    language: "shell",
    command: cmd(
      "cargo add serde --registry kurra",
      '# config: credential-provider = "cargo:token"',
    ),
  },
  {
    ecosystem: "oci",
    label: "Docker",
    language: "shell",
    command: cmd(
      `echo "$KURRA_TOKEN" | docker login kurra.example.com -u token --password-stdin`,
      "docker pull kurra.example.com/library/nginx:1.27",
    ),
  },
  {
    ecosystem: "terraform",
    label: "Terraform",
    language: "shell",
    command: cmd("terraform login kurra.example.com", "terraform init"),
  },
  {
    ecosystem: "maven",
    label: "Maven",
    language: "xml",
    command: cmd(
      "<mirror>",
      "  <id>kurra</id>",
      `  <url>${HOST}/maven/</url>`,
      "  <mirrorOf>*</mirrorOf>",
      "</mirror>",
    ),
  },
  {
    ecosystem: "nuget",
    label: "NuGet",
    language: "shell",
    command: cmd(
      `dotnet nuget add source ${HOST}/nuget/v3/index.json --name kurra`,
      "dotnet add package Newtonsoft.Json",
    ),
  },
  {
    ecosystem: "helm",
    label: "Helm",
    language: "shell",
    command: cmd(
      `helm repo add kurra ${HOST}/helm --username token --password "$KURRA_TOKEN"`,
      "helm install my-nginx kurra/nginx",
    ),
  },
  {
    ecosystem: "apt",
    label: "apt",
    language: "shell",
    command: cmd(
      `echo "deb ${HOST}/apt stable main" | sudo tee /etc/apt/sources.list.d/kurra.list`,
      "sudo apt update",
    ),
  },
  {
    ecosystem: "composer",
    label: "Composer",
    language: "shell",
    command: cmd(
      `composer config repositories.kurra composer ${HOST}/composer/`,
      "composer require monolog/monolog",
    ),
  },
  {
    ecosystem: "rpm",
    label: "RPM",
    language: "shell",
    command: cmd(
      `sudo dnf config-manager --add-repo ${HOST}/rpm/kurra.repo`,
      "sudo dnf install jq",
    ),
  },
  {
    ecosystem: "apk",
    label: "Alpine (apk)",
    language: "shell",
    command: cmd(
      `echo "${HOST}/apk/kurra/v3.20/main" | sudo tee -a /etc/apk/repositories`,
      "sudo apk update",
    ),
  },
  {
    ecosystem: "rubygems",
    label: "RubyGems",
    language: "shell",
    command: cmd(`gem sources --add ${HOST}/rubygems/`, "gem install rack"),
  },
];

const noop = () => undefined;
const ACTIONS: FirstRunEmptyProps["actions"] = {
  addUpstream: { onSelect: noop, doneHref: "#c-first-run-empty" },
  createToken: { onSelect: noop, doneHref: "#c-first-run-empty" },
};

export function Demo(
  props: Partial<Omit<FirstRunEmptyProps, "progress" | "status" | "error">> & {
    progress: FirstRunProgress;
    status?: "ready" | "loading" | "error";
    error?: { message: ReactNode; onRetry?: () => void };
  },
) {
  return (
    <FirstRunEmpty
      {...({
        scope: "Tenant platform-team",
        endpoint: HOST,
        clients: CLIENTS,
        actions: ACTIONS,
        ...props,
      } as FirstRunEmptyProps)}
    />
  );
}

// Scaffold: the specimen's page header row (owned by page-header), above the panel.
function PageBar({ children }: { children: ReactNode }) {
  return (
    <div className="grid w-full max-w-[760px] gap-4">
      <div className="flex flex-wrap items-center gap-2">
        <b className="text-section">Upstreams</b>
        <Chip mono>Tenant platform-team</Chip>
      </div>
      {children}
    </div>
  );
}

const P = (upstreams: number, tokens: number, cachedRequests: number) => ({
  upstreams,
  tokens,
  cachedRequests,
});

export const states = defineStates([
  {
    id: "full-checklist",
    label: "full checklist: 0 of 3 done",
    widths: WIDTHS,
    mask: MASK,
    knownSpecDefect: {
      pixels: 148400,
      allowSizeMismatch: true,
      pixelsByCase: {
        light: { 360: 108300, 840: 126800, 1280: 148400 },
        dark: { 360: 108000, 840: 126200, 1280: 147700 },
      },
      specSelector:
        ".x-composite-ph, .x-composite-tab, .x-composite-codehead, .x-composite-code, .x-fre-endpoint",
      reason:
        "The specimen hand-draws parts the contract composes from real components: a surface header (Panel strip is --bg-subtle), the scope chip only in the page bar (FRE-07 repeats it in the Panel header), an 'Endpoint' label (contract copy: 'Tenant endpoint'), 36px brand-coloured tabs (real Tabs: weight 600 fg-default), a copy row above a bare pre (real Code block: labelled header inside one box, syntax colours) and a verify hint drawn while step 3 is upcoming (contract: only while it is current). Steps 1 and 2 match exactly; the real box is 47px shorter from the code block down.",
    },
    render: () => (
      <PageBar>
        <Demo progress={P(0, 0, 0)} />
      </PageBar>
    ),
  },
  {
    id: "partial-no-permission",
    label: "partial (1 of 3 done) and no permission",
    widths: WIDTHS,
    mask: MASK,
    knownSpecDefect: {
      pixels: 353600,
      allowSizeMismatch: true,
      pixelsByCase: {
        light: { 360: 142100, 840: 243300, 1280: 353600 },
        dark: { 360: 141900, 840: 243600, 1280: 353200 },
      },
      specSelector: "#c-first-run-empty .x-fre-step:last-child",
      reason:
        "At (1,0,0) with a denied token action the specimen draws step 3 as text only and puts 'Ask an organization admin' under step 3; the contract renders the client command block in step 3 in every state (FRE-05, FRE-06) and puts the permission text under the denied step (FRE-09), so the real box is 237px taller. Header differences as in the full checklist.",
    },
    render: () => (
      <Demo
        progress={P(1, 0, 0)}
        doneSummary={{ "add-upstream": "npmjs added" }}
        denied={{ "create-token": { requires: "service_principals:write" } }}
      />
    ),
  },
  {
    id: "token-created",
    label: "token created (2 of 3 done)",
    visual: false,
    render: () => (
      <Demo
        progress={P(1, 1, 0)}
        doneSummary={{
          "add-upstream": "npmjs added",
          "create-token": "1 token",
        }}
        upstreamEcosystems={["npm", "pypi"]}
      />
    ),
  },
  {
    id: "denied-add-upstream",
    label: "no permission to add an upstream",
    visual: false,
    render: () => (
      <Demo
        progress={P(0, 0, 0)}
        denied={{ "add-upstream": { requires: "upstreams:write" } }}
      />
    ),
  },
  {
    id: "compact",
    label: "first package cached",
    visual: false,
    render: () => <CompactDemo />,
  },
  {
    id: "long-command",
    label: "long command",
    visual: false,
    render: () => (
      <Demo
        progress={P(1, 1, 0)}
        clients={[
          {
            ecosystem: "npm",
            label: "npm",
            language: "shell",
            command: `npm config set //kurra.example.com/npm/:_authToken "$KURRA_TOKEN" --location=project --userconfig ./.npmrc-for-a-very-long-workspace-name`,
          },
        ]}
      />
    ),
  },
  {
    id: "flow",
    label: "full flow",
    visual: false,
    render: () => <FlowDemo />,
  },
  {
    id: "loading",
    label: "loading",
    visual: false,
    render: () => <Demo progress={P(0, 0, 0)} status="loading" />,
  },
  {
    id: "error",
    label: "error",
    visual: false,
    render: () => (
      <Demo
        progress={P(0, 0, 0)}
        status="error"
        error={{ message: "Couldn't load setup progress", onRetry: noop }}
      />
    ),
  },
]);

// Mounts with no cached request, then one arrives: the panel collapses to the banner.
function CompactDemo() {
  const [n, setN] = useState(0);
  useEffect(() => setN(1), []);
  return <Demo progress={P(1, 1, n)} />;
}

// The full flow: each action moves the counts; Reload remounts so the "at mount" rule applies.
function FlowDemo() {
  const [key, setKey] = useState(0);
  const [p, setP] = useState(P(0, 0, 0));
  const bump = (k: keyof FirstRunProgress) =>
    setP((prev) => ({ ...prev, [k]: prev[k] + 1 }));
  return (
    <div className="grid gap-4">
      <div className="flex gap-2">
        <button type="button" onClick={() => setKey((k) => k + 1)}>
          Reload
        </button>
        <button type="button" onClick={() => bump("cachedRequests")}>
          Run an install
        </button>
      </div>
      <Demo
        key={key}
        progress={p}
        upstreamEcosystems={p.upstreams > 0 ? ["npm", "pypi"] : []}
        doneSummary={{ "add-upstream": "npmjs added" }}
        actions={{
          addUpstream: {
            onSelect: () => bump("upstreams"),
            doneHref: "#upstreams",
          },
          createToken: {
            onSelect: ({ focusStep }) => {
              bump("tokens");
              focusStep("point-client");
            },
            doneHref: "#tokens",
          },
        }}
      />
    </div>
  );
}
