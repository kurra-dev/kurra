// Copy for Registry > Upstreams. No literal text lives in the components.
const plural = (n: number, one: string, many: string) =>
  `${n.toLocaleString()} ${n === 1 ? one : many}`;

export const upstreamsMessages = {
  pageTitle: "Upstreams",
  documentTitle: "Upstreams | kurra",
  routeKey: "registry/upstreams",
  description: (tenant: string) =>
    `The registries ${tenant} mirrors from: Docker, Helm, APT, Composer and RPM sources you add here. Every other ecosystem pulls from its public registry.`,

  // Gates.
  noPermissionTitle: "You can't view upstreams",
  noPermissionDescription:
    "Seeing the registries this tenant mirrors needs the `upstreams:read` permission.",
  noPermissionAction: "Request access",
  noPermissionReason: "Ask a tenant admin for the Admin role.",
  needsWrite: "Requires upstreams:write",

  // Actions.
  addAction: "Add upstream",
  refreshAction: "Refresh",

  // Toolbar and table.
  filtersLabel: "Filter upstreams",
  searchLabel: "Search upstreams",
  searchPlaceholder: "Search name, address or upstream",
  filterEcosystem: "Ecosystem",
  anyValue: "Any",
  chip: (label: string, value: string) => `${label}: ${value}`,
  searchChip: (q: string) => `Search: ${q}`,
  tableLabel: "Upstreams",
  resultsHeading: "Upstreams",
  rowLabel: (name: string, ecosystem: string) => `${name}, ${ecosystem}`,
  colHealth: "Status",
  colName: "Name",
  colEcosystem: "Ecosystem",
  colAddress: "Clients use",
  colUpstream: "Upstream",
  colCredential: "Credential",
  colCreated: "Added",
  colActions: "Actions",
  selfHosted: "Self-hosted",
  publishedTag: "Published",
  credentialNone: "None",
  credentialHidden: "Requires credentials:read",
  healthNotTracked: "Not tracked",
  resultAnnouncement: (n: number) =>
    n === 0
      ? "No upstreams match"
      : `${plural(n, "upstream", "upstreams")} shown`,

  // Health (rolling success rate from real traffic; never a probe).
  healthOk: "Healthy",
  healthDegraded: "Degraded",
  healthDown: "Down",
  healthUnknown: "No traffic yet",
  healthDetail: (successes: number, total: number, minutes: number) =>
    `${successes} of ${total} requests succeeded in the last ${minutes} minutes`,
  healthUnknownDetail:
    "Too little traffic in the recent window to judge. This is a rolling rate from real requests, not a probe.",

  // Empty and error states.
  emptyTitle: "No upstreams yet",
  emptyDescription:
    "Add a Docker, Helm, APT, Composer or RPM upstream to start mirroring it. Other ecosystems already pull from their public registries.",
  noMatchTitle: "No upstreams match these filters",
  loadError: "Couldn't load the upstreams.",
  partialError: (names: string) => `Couldn't load the ${names} upstreams.`,
  retry: "Retry",

  // Built-in registries.
  builtInTitle: "Built-in registries",
  builtInDescription:
    "These ecosystems pull from one public registry each. There is nothing to add; a credential for a private copy is set under Credentials.",
  builtInTableLabel: "Built-in registries",
  builtInNpmNote:
    "npm can point at another registry with the tenant's npm_upstream_url setting.",
  colRegistry: "Registry",
  builtInLabel: (name: string) => `${name}, built in`,

  // Add dialog.
  addTitle: "Add upstream",
  addDescription:
    "Choose what to mirror, then say where clients reach it and where it pulls from. Every request kurra makes is authenticated with a credential you attach afterwards.",
  addScope: (tenant: string) => `Tenant ${tenant}`,
  addSubmit: "Add upstream",
  ecosystemGroup: "Ecosystem",
  kindGroup: "Kind",
  nameLabel: "Name",
  nameDescription: "How this upstream is listed, for example Docker Hub.",
  nameRequired: "Enter a name.",
  nameTooLong: (max: number) => `Use at most ${max} characters.`,
  hostnameLabel: "Hostname",
  hostnameDescription:
    "The bare host your clients connect to, with no scheme, port or path. It must be unique across kurra.",
  hostnameRequired: "Enter the hostname clients will use.",
  hostnameInvalid:
    "Use only the host, for example mirror.acme.internal: no scheme, path, port or spaces.",
  hostnameTaken: "That hostname is already in use. Choose another.",
  upstreamHostLabel: "Upstream host",
  upstreamHostDescription:
    "The real registry this hostname mirrors, as host or host:port, for example registry-1.docker.io.",
  upstreamHostRequired: "Enter the registry to pull from.",
  upstreamHostInvalid:
    "Use a host or host:port with no scheme or path, for example registry-1.docker.io.",
  slugLabel: "Slug",
  slugDescription: (ecosystem: string, slug: string) =>
    `The path segment clients use: /${ecosystem}/${slug || "<slug>"}/. Unique within this tenant.`,
  slugRequired: "Enter a slug.",
  slugInvalid:
    "Use letters, digits, hyphen, underscore or dot only: one path segment, with no spaces or slashes.",
  slugTooLong: (max: number) => `Use at most ${max} characters.`,
  slugTaken: "That slug is already used by another upstream in this tenant.",
  baseLabel: "Upstream base URL",
  baseDescription: "The repository this upstream mirrors.",
  baseRequired: "Enter the repository URL.",
  baseInvalid:
    "Use an absolute http or https URL with no username or password.",
  kindMirror: "Mirror",
  kindMirrorDescription: "Pull through and cache an existing repository.",
  kindPublished: "Published",
  kindPublishedDescription:
    "A self-hosted repository you upload packages into.",
  kindPublishedLocked:
    "Published repositories need the private registry add-on.",
  secretsNote:
    "To authenticate against this registry, add a credential after the upstream exists. No secret is entered here.",
  addAnotherCreated: (name: string) => `Added upstream ${name}`,
  createFailed: (reason: string) => `Couldn't add the upstream. ${reason}`,
  quotaExceeded: (reason: string) =>
    `${reason} Remove an upstream or ask an organization owner to raise the limit.`,
  ssrfHelp:
    "kurra only fetches from public addresses: loopback, link-local and private networks are refused, and the host must resolve.",
  ssrfAllowlistLink: "Allow a private network in organization settings",
  ssrfAllowlistPlain:
    "An organization admin can allow a private network range with the private-network allowlist (Enterprise).",
  ecosystemChoice: {
    docker: {
      title: "Docker / OCI",
      description: "A container registry, served on its own hostname.",
    },
    helm: {
      title: "Helm",
      description: "An OCI Helm chart registry, on its own hostname.",
    },
    apt: {
      title: "APT",
      description: "A Debian or Ubuntu repository, under a slug.",
    },
    composer: {
      title: "Composer",
      description: "A Packagist-style PHP repository, under a slug.",
    },
    rpm: {
      title: "RPM",
      description: "A yum or dnf repository, under a slug.",
    },
  },

  // Detail drawer.
  drawerTitle: (name: string) => name,
  drawerDescription: "How clients reach this upstream and where it pulls from.",
  drawerScope: (tenant: string) => `Tenant ${tenant}`,
  notFoundTitle: "That upstream doesn't exist",
  notFoundDescription:
    "It was removed, or it belongs to another tenant. Pick one from the list.",
  notFoundAction: "Back to upstreams",
  factEcosystem: "Ecosystem",
  factKind: "Kind",
  factAddress: "Clients connect to",
  factUpstream: "Pulls from",
  factCredential: "Credential",
  factHealth: "Health",
  factAdded: "Added",
  factId: "ID",
  kindMirrorValue: "Mirror",
  kindPublishedValue: "Published (self-hosted)",
  noUpstreamPublished: "Not applicable: packages are uploaded here",
  credentialNoneDetail:
    "No credential is set, so kurra asks this registry anonymously. Registries that need a login will refuse it.",
  credentialSet: (label: string) => label,
  manageCredential: "Manage credential",
  addCredential: "Add a credential",
  connectTitle: "Point a client at it",
  connectLabel: "Client configuration",
  connectNote:
    "Replace the placeholders. The token is a kurra token from Access > Tokens.",
  openAsPage: "Open as page",
  copyAddress: "Copy address",
  copyUpstream: "Copy upstream",
  copyId: "Copy ID",
  copiedAddress: "Copied the address",
  copyFailed: "Couldn't copy. Select the address and copy it by hand.",
  closeDrawer: "Close",

  // Row menu.
  openDetails: "Open details",
  rowMenu: (name: string) => `Actions for ${name}`,
  deleteAction: "Delete upstream",

  // Delete.
  deleteTitle: (name: string) => `Delete ${name}?`,
  deleteScope: (tenant: string) => `Tenant ${tenant}`,
  deleteEffectBefore: "This permanently removes the upstream ",
  deleteEffectAfter: ". Clients stop resolving through it at once.",
  deleteClientImpact: (address: string) =>
    `Requests to ${address} fail until an upstream is added again. Artifacts already cached are kept, not purged.`,
  deleteCredentialConsequence: (label: string) =>
    `Its credential (${label}) is deleted with it.`,
  deleteNoCredentialConsequence: "No credential is attached.",
  deleteCredentialMaybe:
    "A credential attached to it, if there is one, is deleted with it.",
  deleteConfirm: "Delete upstream",
  deleteFailed: (name: string, reason: string) =>
    `Couldn't delete ${name}. ${reason}`,
  deleted: (name: string) => `Deleted upstream ${name}`,
  reasonFallback: "Try again.",
} as const;

export type UpstreamsMessages = typeof upstreamsMessages;
