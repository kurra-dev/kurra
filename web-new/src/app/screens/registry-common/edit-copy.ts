// Copy of the shared Edit dialog. No literal text lives in the components.
export const editMessages = {
  title: (name: string) => `Edit ${name}`,
  description:
    "Change what can change. The slug, ecosystem and addressing are fixed because clients and lockfiles record the URL.",
  submit: "Save changes",
  saved: (name: string) => `Saved ${name}`,
  failed: (reason: string) => `Couldn't save the changes. ${reason}`,
  nothing: "Nothing changed.",
  scope: (tenant: string) => `Tenant ${tenant}`,
  nameLabel: "Name",
  nameRequired: "Enter a name.",
  nameTooLong: (max: number) => `Use at most ${max} characters.`,
  upstreamUrlLabel: "Upstream URL",
  upstreamUrlHelp:
    "Where this mirror pulls from. Changing it changes what clients get for names not yet cached.",
  credentialLabel: "Credential",
  credentialNone: "None (anonymous)",
  credentialHelp: "How kurra signs in to the upstream.",
  credentialHidden:
    "Listing credentials needs credentials:read, so the credential can't be changed here.",
  retentionLabel: "Retention",
  retentionUnit: "days",
  retentionHelp:
    "How long it stays restorable once removed, from 1 to 3650 days. After that its content is purged.",
  strictLabel: "Strict mode",
  strictHelp:
    "On, only names a reservation of this registry covers can be published. Off, any name can be published (never a name a mirror of the tenant already serves).",
  strictLocked:
    "Strict mode can't be changed on a plan without hosted registries.",
  intInvalid: (min: number, max: number) =>
    `Enter a whole number from ${min} to ${max}.`,
} as const;
