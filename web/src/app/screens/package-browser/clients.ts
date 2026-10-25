/* eslint-disable lingui/no-unlocalized-strings -- ecosystem product names and the client commands people copy; neither is translated */
import type { FirstRunClient } from "@/components/first-run-empty";

const cmd = (...lines: string[]) => lines.join("\n");

/** The "point your client" tabs, with the tenant endpoint (this origin) in every command. */
export function buildClients(endpoint: string): readonly FirstRunClient[] {
  const host = endpoint.replace(/^https?:\/\//, "");
  return [
    {
      ecosystem: "npm",
      label: "npm",
      language: "shell",
      command: cmd(
        `npm config set registry ${endpoint}/npm/`,
        `npm config set //${host}/npm/:_authToken "$KURRA_TOKEN"`,
        "npm install lodash-es",
      ),
    },
    {
      ecosystem: "pypi",
      label: "PyPI",
      language: "shell",
      command: cmd(
        `pip config set global.index-url ${endpoint}/pypi/simple/`,
        "pip install requests",
      ),
    },
    {
      ecosystem: "go",
      label: "Go",
      language: "shell",
      command: cmd(
        `go env -w GOPROXY=${endpoint}/go,direct`,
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
        `echo "$KURRA_TOKEN" | docker login ${host} -u token --password-stdin`,
        `docker pull ${host}/library/nginx:1.27`,
      ),
    },
    {
      ecosystem: "terraform",
      label: "Terraform",
      language: "shell",
      command: cmd(`terraform login ${host}`, "terraform init"),
    },
    {
      ecosystem: "maven",
      label: "Maven",
      language: "xml",
      command: cmd(
        "<mirror>",
        "  <id>kurra</id>",
        `  <url>${endpoint}/maven/</url>`,
        "  <mirrorOf>*</mirrorOf>",
        "</mirror>",
      ),
    },
    {
      ecosystem: "nuget",
      label: "NuGet",
      language: "shell",
      command: cmd(
        `dotnet nuget add source ${endpoint}/nuget/v3/index.json --name kurra`,
        "dotnet add package Newtonsoft.Json",
      ),
    },
    {
      ecosystem: "helm",
      label: "Helm",
      language: "shell",
      command: cmd(
        `helm repo add kurra ${endpoint}/helm --username token --password "$KURRA_TOKEN"`,
        "helm install my-nginx kurra/nginx",
      ),
    },
    {
      ecosystem: "composer",
      label: "Composer",
      language: "shell",
      command: cmd(
        `composer config repositories.kurra composer ${endpoint}/composer/`,
        "composer require monolog/monolog",
      ),
    },
    {
      ecosystem: "apt",
      label: "apt",
      language: "shell",
      command: cmd(
        `echo "deb ${endpoint}/apt/kurra/ stable main" | sudo tee /etc/apt/sources.list.d/kurra.list`,
        "sudo apt update && sudo apt install jq",
      ),
    },
    {
      ecosystem: "rpm",
      label: "RPM",
      language: "shell",
      command: cmd(
        `sudo dnf config-manager --add-repo ${endpoint}/rpm/kurra.repo`,
        "sudo dnf install jq",
      ),
    },
    {
      ecosystem: "apk",
      label: "Alpine apk",
      language: "shell",
      command: cmd(
        `echo "${endpoint}/apk/kurra/v3.20/main" | sudo tee -a /etc/apk/repositories`,
        "sudo apk update && sudo apk add jq",
      ),
    },
    {
      ecosystem: "rubygems",
      label: "RubyGems",
      language: "shell",
      command: cmd(
        `gem sources --add ${endpoint}/rubygems/`,
        "gem install rack",
      ),
    },
  ];
}
