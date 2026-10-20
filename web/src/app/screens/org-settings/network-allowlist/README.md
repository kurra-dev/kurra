# Network allowlist (section of Organization > Settings)

Section id `network-allowlist`, anchor `#network-allowlist` (`settingsSectionHref("network-allowlist")`, which the Mirrors
page links to from a refused private-network upstream). Registered in `../sections.ts`; this folder holds everything else.

kurra refuses to fetch from private, loopback and link-local addresses so a mirror can't be pointed at a machine inside the
network. An organization on the enterprise edition with the `private_network_allowlist` plan may except specific ranges or
hostnames (an internal Artifactory, say). This section lists those exceptions and adds and removes them. They apply to every
tenant of the organization, which is why the add dialog warns about broad ranges.

## What the person can do

| Does                                                                   | Needs                                          | API                                                   |
| ---------------------------------------------------------------------- | ---------------------------------------------- | ----------------------------------------------------- |
| See the entries: range or hostname, description, who added it and when | `network_allowlist:read` (owner, auditor)      | `GET /organizations/{o}/network-allowlist`            |
| Add an entry (range or hostname, optional description)                 | `network_allowlist:write` (owner) and the plan | `POST /organizations/{o}/network-allowlist`           |
| Remove an entry, after a confirmation that says what changes           | `network_allowlist:write` and the plan         | `DELETE /organizations/{o}/network-allowlist/{entry}` |

## States

- **No `network_allowlist:read`**: the page leaves the section out and requests nothing.
- **Edition without the feature** (`edition` is `oss` or `saas`): the page shows only the note "Network allowlist isn't
  available on ...". Kurra's hosted service never offers it; adding entries there would do nothing.
- **Plan without `private_network_allowlist`**: the section stays as the locked state. The list is not requested.
- **Loading the plan**: the section waits for the entitlements before it asks for the list (so the two cases above never
  cost a request).
- **Read-only** (auditor): the list shows; Add and each row's Remove are unavailable with the reason.
- **Empty**: the table's empty state says what the allowlist is for and warns that a broad range lets every tenant reach
  everything inside it.
- **At the limit** (`meta.limit`, 100): Add is unavailable with the reason.

## Add dialog

Fields: range or hostname (mono), description (optional, 200 characters). The range is checked as the user types the same
way the server checks it (`network-allowlist-model.ts`, mirroring `enterprise/netallowlist` `ParsePrefix`):

- a CIDR, or a bare address that becomes /32 or /128, lying entirely inside the private, link-local, CGNAT and
  multicast ranges the guard blocks (`0.0.0.0/0`, a public range: "too broad"), and never covering a cloud
  control-plane address (all of `169.254.0.0/16`, `fd00:ec2::/32`, `fd20:ce::254`, `168.63.129.16`, `100.100.100.200`,
  `192.0.0.192`; `100.64.0.0/10` and `fc00::/7` each contain one) or the local host (loopback `127.0.0.0/8` and
  `::1`, and the unspecified `0.0.0.0` and `::`: "reserved");
- else a hostname pattern: an exact name or `*.domain`, labels of letters, digits, hyphens and underscores; `localhost`,
  `*.localhost`, the docker aliases (`host.docker.internal`, ...) and the cloud metadata names
  (`metadata.google.internal`, ...) are refused.

When the canonical form differs from what was typed (`10.20.5.1` is stored as `10.20.5.1/32`, a host bit is cleared) the help
line says "Saved as ...". A duplicate (by canonical form) is caught before asking. A server 409 or 422 shows on the field it
names (`prefix`, `description`), 403 says the plan lacks the feature or the list is full. Closing with typed input asks
"Discard changes?".

The server stays the authority: the client check is a pre-check, and IPv6 written with an embedded IPv4 tail is left to the
server.

## Remove

A plain confirmation (nothing but the entry is deleted): "Private addresses matching X stop being allowed." with the
consequences (a mirror whose upstream is in the range stops fetching until it is allowed again; new mirrors can't be pointed
at it; recorded in the audit log). A 404 reads as "already removed".

## Conventions kept and one deviation

Reuses the shared `Timestamp`, `Table` ledger (bounded `scroll="self"`, `isolate`, sticky header), the row `DropdownMenu`,
`CreateEditDialog` and `ConfirmDialog`. The dialogs are local state, not URL search params: the settings route has no
search-param schema yet and the sections' test harness renders without a router.

## Tests

`network-allowlist-model.test.ts` (parity table with the server's rules), `network-allowlist.test.tsx` (list, empty,
read-only, limit, load failure, add with client and server errors, remove, and the page-level locked, edition and omitted
states with no request), `network-allowlist.pseudo.test.tsx` (no untranslated text, including both dialogs). End to end:
`e2e/app/org-settings-network-allowlist.spec.ts` with `e2e/app/fixtures/org-network-allowlist.ts` (axe light and dark for the
list, the add dialog with an error and the remove confirmation, empty, narrow viewport, locked, edition note, add, validation,
remove, read-only). The Mirrors test asserts the refusal link resolves to `#network-allowlist`.
