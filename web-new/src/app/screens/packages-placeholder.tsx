import { useAuth } from "../lib/auth";

export type PackagesSearch = {
  ecosystem?: string;
  name?: string;
  version?: string;
  path?: string;
  q?: string;
};

// Foundation placeholder for Search (/packages): prints the parsed search params and the signed-in
// identity so routing, the guard and the API client are verifiable end to end. Replaced by the Search page.
export function PackagesPlaceholder({ search }: { search: PackagesSearch }) {
  const { me } = useAuth();
  return (
    <main data-slot="packages-placeholder" className="flex flex-col gap-4 p-6">
      <h1 className="text-page text-fg-default">Search</h1>
      <dl className="grid grid-cols-[max-content_1fr] gap-x-4 gap-y-1 text-body">
        <dt className="text-fg-muted">Tenant</dt>
        <dd data-testid="tenant-name">{me.tenant.name}</dd>
        <dt className="text-fg-muted">Organization</dt>
        <dd>{me.organization.name}</dd>
        <dt className="text-fg-muted">User</dt>
        <dd>{me.login ?? me.user_id}</dd>
        <dt className="text-fg-muted">Role</dt>
        <dd>{me.role}</dd>
      </dl>
      <pre data-testid="search-params" className="text-mono text-fg-muted">
        {JSON.stringify(search, null, 2)}
      </pre>
    </main>
  );
}
