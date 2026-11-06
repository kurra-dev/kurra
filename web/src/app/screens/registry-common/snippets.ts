// Client snippets for a registry: how to configure a client, publish to a hosted registry and install from either kind.
// Shapes follow docs/<ecosystem>/*.md and the hosted handlers (internal/api, internal/*hosted). Placeholders are
// `<UPPER_CASE>` (the code block marks them); the token is a kurra token from Access > Tokens, never a literal.
import { t } from "@lingui/core/macro";

import type { CodeBlockTab } from "@/components/code-block";

import type { Registry } from "../../lib/types-registries";
import { clientUrl, shortUrl } from "./registry-model";

export type SnippetStep = "configure" | "publish" | "install";

type Lang = NonNullable<CodeBlockTab["language"]>;
interface Block {
  language: Lang;
  code: string;
}
interface Plan {
  configure?: Block;
  publish?: Block;
  install: Block;
}

export interface SnippetContext {
  registry: Registry;
  /** The public base URL: the host of the admin API and of every path-addressed registry. */
  origin: string;
  tenantId: string;
  /** Whether the deployment serves Homebrew's metadata at <origin>/homebrew/api/ (discovery); on when unknown. */
  homebrewMetadata?: boolean;
}

const lines = (...l: string[]) => l.join("\n");
const TOKEN = "$KURRA_TOKEN";

const envName = (slug: string) => slug.toUpperCase().replace(/[^A-Z0-9]/g, "_");

/** The admin API route a hosted registry takes uploads on (go, composer, terraform, apt, rpm, apk, helm). */
const adminPath = (c: SnippetContext, tail: string) =>
  `${c.origin}/api/v1/tenants/${c.tenantId}/registries/${c.registry.id}/${tail}`;

const upload = (c: SnippetContext, tail: string, fields: string[]) =>
  lines(
    `curl -X POST -H "Authorization: Bearer ${TOKEN}" \\`,
    ...fields.map((f) => `  -F ${f} \\`),
    `  ${adminPath(c, tail)}`,
  );

function plan(c: SnippetContext): Plan {
  const r = c.registry;
  const hosted = r.kind === "hosted";
  const url = clientUrl(r, c.origin);
  const bare = url.replace(/\/$/, "");
  const host = shortUrl(url).split("/")[0] ?? "";
  const slug = r.slug;
  switch (r.ecosystem) {
    case "npm":
      return {
        configure: {
          language: "ini",
          code: lines(
            "# .npmrc",
            `registry=${url}`,
            `//${shortUrl(url)}/:_authToken=<KURRA_TOKEN>`,
          ),
        },
        publish: { language: "shell", code: "npm publish" },
        install: { language: "shell", code: "npm install <PACKAGE>" },
      };
    case "pypi":
      return {
        configure: {
          language: "ini",
          code: lines(
            "# pip.conf",
            "[global]",
            `index-url = https://__token__:<KURRA_TOKEN>@${shortUrl(url)}/simple/`,
          ),
        },
        publish: {
          language: "shell",
          code: `twine upload --repository-url ${url}legacy/ --username __token__ --password "${TOKEN}" dist/*`,
        },
        install: { language: "shell", code: "pip install <PACKAGE>" },
      };
    case "maven":
      return {
        configure: {
          language: "xml",
          code: lines(
            "<!-- ~/.m2/settings.xml -->",
            "<settings>",
            "  <servers>",
            "    <server>",
            "      <id>kurra</id>",
            "      <username>token</username>",
            "      <password>${env.KURRA_TOKEN}</password>",
            "    </server>",
            "  </servers>",
            ...(hosted
              ? []
              : [
                  "  <mirrors>",
                  "    <mirror>",
                  "      <id>kurra</id>",
                  "      <mirrorOf>central</mirrorOf>",
                  `      <url>${url}</url>`,
                  "    </mirror>",
                  "  </mirrors>",
                ]),
            "</settings>",
          ),
        },
        publish: {
          language: "xml",
          code: lines(
            "<!-- pom.xml, then run: mvn deploy -->",
            "<distributionManagement>",
            "  <repository>",
            "    <id>kurra</id>",
            `    <url>${url}</url>`,
            "  </repository>",
            "  <snapshotRepository>",
            "    <id>kurra</id>",
            `    <url>${url}</url>`,
            "  </snapshotRepository>",
            "</distributionManagement>",
          ),
        },
        install: { language: "shell", code: "mvn dependency:resolve" },
      };
    case "nuget":
      return {
        configure: {
          language: "shell",
          code: `dotnet nuget add source ${url}v3/index.json --name ${slug} --username token --password "${TOKEN}" --store-password-in-clear-text`,
        },
        publish: {
          language: "shell",
          code: `dotnet nuget push <PACKAGE>.nupkg --source ${url}v3/index.json --api-key "${TOKEN}"`,
        },
        install: {
          language: "shell",
          code: `dotnet add package <PACKAGE> --source ${slug}`,
        },
      };
    case "go":
      return {
        configure: {
          language: "shell",
          code: lines(
            `export GOPROXY=${bare}`,
            ...(hosted ? ["export GONOSUMDB=<MODULE_PREFIX>/*"] : []),
            `echo "machine ${host} login token password ${TOKEN}" >> ~/.netrc`,
          ),
        },
        ...(hosted
          ? {
              publish: {
                language: "shell" as const,
                code: upload(c, "go-modules", [
                  "module=<MODULE_PATH>",
                  "version=<VERSION>",
                  "zip=@<MODULE>.zip",
                ]),
              },
            }
          : {}),
        install: { language: "shell", code: "go get <MODULE_PATH>@<VERSION>" },
      };
    case "cargo":
      return {
        configure: {
          language: "toml",
          code: hosted
            ? lines(
                "# .cargo/config.toml",
                `[registries.${slug}]`,
                `index = "sparse+${url}"`,
                "",
                `# export CARGO_REGISTRIES_${envName(slug)}_TOKEN=${TOKEN}`,
              )
            : lines(
                "# .cargo/config.toml",
                "[source.crates-io]",
                `replace-with = "${slug}"`,
                "",
                `[source.${slug}]`,
                `registry = "sparse+${url}"`,
              ),
        },
        publish: {
          language: "shell",
          code: `cargo publish --registry ${slug}`,
        },
        install: {
          language: "shell",
          code: hosted
            ? `cargo add <CRATE> --registry ${slug}`
            : "cargo add <CRATE>",
        },
      };
    case "rubygems":
      return {
        configure: {
          language: "shell",
          code: `bundle config set --global ${bare} token:${TOKEN}`,
        },
        publish: {
          language: "shell",
          code: `GEM_HOST_API_KEY="${TOKEN}" gem push <GEM>.gem --host ${bare}`,
        },
        install: {
          language: "text",
          code: lines(`source "${bare}"`, `gem "<GEM>"`),
        },
      };
    case "composer":
      return {
        configure: {
          language: "shell",
          code: lines(
            `composer config repositories.${slug} composer ${bare}`,
            `composer config http-basic.${host} token "${TOKEN}"`,
          ),
        },
        ...(hosted
          ? {
              publish: {
                language: "shell" as const,
                code: upload(c, "composer-packages", [
                  "version=<VERSION>",
                  "zip=@<PACKAGE>.zip",
                ]),
              },
            }
          : {}),
        install: {
          language: "shell",
          code: "composer require <VENDOR>/<PACKAGE>",
        },
      };
    case "terraform":
      return {
        configure: {
          language: "hcl",
          code: lines(
            "# ~/.terraformrc",
            `credentials "${host}" {`,
            `  token = "<KURRA_TOKEN>"`,
            "}",
          ),
        },
        ...(hosted
          ? {
              publish: {
                language: "shell" as const,
                code: upload(c, "terraform-modules", [
                  "namespace=<NAMESPACE>",
                  "name=<NAME>",
                  "system=<SYSTEM>",
                  "version=<VERSION>",
                  "archive=@<MODULE>.tar.gz",
                ]),
              },
            }
          : {}),
        install: {
          language: "hcl",
          code: lines(
            `module "<NAME>" {`,
            `  source = "${host}/<NAMESPACE>/<NAME>/<SYSTEM>"`,
            "}",
          ),
        },
      };
    case "apt":
      return {
        configure: {
          language: "shell",
          code: lines(
            `echo "deb [signed-by=/etc/apt/keyrings/${slug}.asc] ${url} <SUITE> <COMPONENT>" | sudo tee /etc/apt/sources.list.d/${slug}.list`,
            `echo "machine ${url} login token password ${TOKEN}" | sudo tee /etc/apt/auth.conf.d/${slug}.conf`,
          ),
        },
        ...(hosted
          ? {
              publish: {
                language: "shell" as const,
                code: upload(c, "apt-packages", [
                  "deb=@<PACKAGE>.deb",
                  "suite=<SUITE>",
                  "component=main",
                ]),
              },
            }
          : {}),
        install: {
          language: "shell",
          code: "sudo apt update && sudo apt install <PACKAGE>",
        },
      };
    case "rpm":
      return {
        configure: {
          language: "ini",
          code: lines(
            `# /etc/yum.repos.d/${slug}.repo`,
            `[${slug}]`,
            `name=${r.display_name}`,
            `baseurl=${url}`,
            "enabled=1",
            "username=token",
            "password=<KURRA_TOKEN>",
          ),
        },
        ...(hosted
          ? {
              publish: {
                language: "shell" as const,
                code: upload(c, "rpm-packages", ["rpm=@<PACKAGE>.rpm"]),
              },
            }
          : {}),
        install: { language: "shell", code: "sudo dnf install <PACKAGE>" },
      };
    case "apk":
      return {
        configure: {
          language: "shell",
          code: lines(
            ...(hosted
              ? [
                  `sudo curl -fsSL -H "Authorization: Bearer ${TOKEN}" ${bare}/keys/<KEY_NAME>.rsa.pub -o /etc/apk/keys/<KEY_NAME>.rsa.pub`,
                ]
              : []),
            `echo "https://token:${TOKEN}@${shortUrl(url).replace(/\/$/, "")}/<BRANCH>/<REPOSITORY>" | sudo tee -a /etc/apk/repositories`,
          ),
        },
        ...(hosted
          ? {
              publish: {
                language: "shell" as const,
                code: upload(c, "apk-packages", [
                  "apk=@<PACKAGE>.apk",
                  "branch=<BRANCH>",
                  "repository=main",
                ]),
              },
            }
          : {}),
        install: {
          language: "shell",
          code: "sudo apk update && sudo apk add <PACKAGE>",
        },
      };
    case "docker":
      return {
        configure: {
          language: "shell",
          code: `echo "${TOKEN}" | docker login ${host} --username token --password-stdin`,
        },
        publish: {
          language: "shell",
          code: lines(
            `docker tag <IMAGE>:<TAG> ${host}/<REPOSITORY>:<TAG>`,
            `docker push ${host}/<REPOSITORY>:<TAG>`,
          ),
        },
        install: {
          language: "shell",
          code: `docker pull ${host}/<REPOSITORY>:<TAG>`,
        },
      };
    case "helm": {
      if (r.addressing === "hostname")
        return {
          configure: {
            language: "shell",
            code: `echo "${TOKEN}" | helm registry login ${host} --username token --password-stdin`,
          },
          publish: {
            language: "shell",
            code: `helm push <CHART>-<VERSION>.tgz oci://${host}/<REPOSITORY>`,
          },
          install: {
            language: "shell",
            code: `helm pull oci://${host}/<REPOSITORY>/<CHART> --version <VERSION>`,
          },
        };
      return {
        configure: {
          language: "shell",
          code: lines(
            `helm repo add ${slug} ${bare} --username token --password "${TOKEN}"`,
            "helm repo update",
          ),
        },
        publish: {
          language: "shell",
          code: `curl -u "token:${TOKEN}" -F chart=@<CHART>-<VERSION>.tgz ${url}api/charts`,
        },
        install: {
          language: "shell",
          code: `helm install <RELEASE> ${slug}/<CHART>`,
        },
      };
    }
    case "homebrew":
      // docs/homebrew/README.md: brew rewrites ghcr.io bottle URLs to the artifact domain, and without NO_FALLBACK it
      // retries a failed bottle at ghcr.io with the same token.
      return {
        configure: {
          language: "shell",
          code: lines(
            "# ~/.zprofile or ~/.bash_profile",
            `export HOMEBREW_ARTIFACT_DOMAIN=${bare}`,
            "export HOMEBREW_ARTIFACT_DOMAIN_NO_FALLBACK=1  # required: without it brew sends the token to ghcr.io",
            `export HOMEBREW_DOCKER_REGISTRY_TOKEN=${TOKEN}`,
            ...(c.homebrewMetadata === false
              ? []
              : [`export HOMEBREW_API_DOMAIN=${c.origin}/homebrew/api`]),
          ),
        },
        install: {
          language: "shell",
          code: lines(
            "# Check the setup first",
            `[ "$HOMEBREW_ARTIFACT_DOMAIN_NO_FALLBACK" = 1 ] || echo "Set HOMEBREW_ARTIFACT_DOMAIN_NO_FALLBACK=1 before using brew" >&2`,
            "brew config | grep -E '^HOMEBREW_(API|ARTIFACT)_DOMAIN'",
            `curl -fsS -o /dev/null -H "Authorization: Bearer $HOMEBREW_DOCKER_REGISTRY_TOKEN" "$HOMEBREW_ARTIFACT_DOMAIN/v2/" && echo "kurra accepts the token"`,
            "",
            "brew install <FORMULA>",
          ),
        },
      };
    default:
      return {
        install: { language: "shell", code: `# ${url}` },
      };
  }
}

/** The tab names, resolved when the tabs are built so they follow the active locale. */
const label = (step: SnippetStep): string =>
  step === "configure"
    ? t({
        id: "registry-common.snippet-configure",
        message: "Configure",
        comment:
          "Tab name for the snippet that sets up a package client to use the registry. A verb.",
      })
    : step === "publish"
      ? t({
          id: "registry-common.snippet-publish",
          message: "Publish",
          comment:
            "Tab name for the snippet that publishes a package to a hosted registry. A verb.",
        })
      : t({
          id: "registry-common.snippet-install",
          message: "Install",
          comment:
            "Tab name for the snippet that installs a package from the registry. A verb.",
        });

/**
 * The tabs for one registry: Configure (the client's config), Publish (hosted only) and Install. A tab a registry has no
 * content for is left out (a mirror never has Publish).
 */
export function snippetTabs(c: SnippetContext): CodeBlockTab[] {
  const p = plan(c);
  const hosted = c.registry.kind === "hosted";
  const steps: [SnippetStep, Block | undefined][] = [
    ["configure", p.configure],
    ["publish", hosted ? p.publish : undefined],
    ["install", p.install],
  ];
  return steps.flatMap(([id, block]) =>
    block
      ? [{ id, label: label(id), code: block.code, language: block.language }]
      : [],
  );
}

/** Ecosystems whose hosted registry takes uploads through a native client (the rest use the admin upload API). */
export const NATIVE_PUBLISH = new Set([
  "npm",
  "pypi",
  "maven",
  "nuget",
  "cargo",
  "rubygems",
  "docker",
]);

/** Ecosystems a person can host here: all 14. Kept as a list so a page can offer them in one order. */
export const HOSTABLE = [
  "npm",
  "pypi",
  "maven",
  "nuget",
  "cargo",
  "go",
  "rubygems",
  "composer",
  "terraform",
  "apt",
  "rpm",
  "apk",
  "docker",
  "helm",
] as const;
