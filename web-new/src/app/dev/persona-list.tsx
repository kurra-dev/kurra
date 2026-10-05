import { useState } from "react";

import { switchPersona, usePersonas, type Persona } from "./personas-api";

export const UNAVAILABLE_HINT =
  "No persona endpoints. Start the stack with make dev-up-personas (or a -tags devlogin server).";

interface Group {
  key: string;
  org: string;
  tenant: string;
  slug: string;
  personas: Persona[];
}

function groupPersonas(personas: Persona[]): Group[] {
  const groups = new Map<string, Group>();
  for (const p of personas) {
    const group = groups.get(p.tenant_id) ?? {
      key: p.tenant_id,
      org: p.org_name,
      tenant: p.tenant_name,
      slug: p.tenant_slug,
      personas: [],
    };
    group.personas.push(p);
    groups.set(p.tenant_id, group);
  }
  return [...groups.values()];
}

/** Signs in as a persona, then runs `onSwitched` (a reload, or a move to the app). */
export function PersonaList({
  currentUserId,
  currentTenantId,
  onSwitched,
}: {
  currentUserId?: string;
  currentTenantId?: string;
  onSwitched: () => void;
}) {
  const state = usePersonas();
  const [busy, setBusy] = useState<string | null>(null);
  const [error, setError] = useState<string | null>(null);

  if (state.status === "loading")
    return <p className="text-small text-fg-muted">Loading personas</p>;
  if (state.status === "unavailable")
    return <p className="text-small text-fg-muted">{UNAVAILABLE_HINT}</p>;
  if (state.status === "error")
    return (
      <p role="alert" className="text-small text-fg-muted">
        Could not load personas: {state.message}
      </p>
    );

  const select = async (p: Persona) => {
    setBusy(`${p.user_id}/${p.tenant_id}`);
    setError(null);
    try {
      await switchPersona(p);
      onSwitched();
    } catch (e) {
      setBusy(null);
      setError(e instanceof Error ? e.message : String(e));
    }
  };

  return (
    <div className="flex flex-col gap-3">
      {groupPersonas(state.personas).map((group) => (
        <section key={group.key} aria-label={`${group.org} ${group.tenant}`}>
          <h3 className="text-small-strong text-fg-default">
            {group.org} / {group.tenant}
            <span className="ml-1 text-fg-subtle">{group.slug}</span>
          </h3>
          <ul className="m-0 mt-1 flex list-none flex-col gap-1 p-0">
            {group.personas.map((p) => {
              const current =
                p.user_id === currentUserId && p.tenant_id === currentTenantId;
              const id = `${p.user_id}/${p.tenant_id}`;
              return (
                <li key={id}>
                  <button
                    type="button"
                    aria-current={current ? "true" : undefined}
                    disabled={busy !== null}
                    onClick={() => void select(p)}
                    className="flex w-full items-center justify-between gap-2 rounded-control border border-border-default bg-bg-surface px-2 py-1 text-left text-small text-fg-default hover:bg-bg-subtle aria-[current=true]:border-border-strong aria-[current=true]:bg-bg-subtle"
                  >
                    <span>
                      <span className="text-small-strong">{p.role_name}</span>
                      <span className="ml-2 text-fg-muted">
                        {p.email.split("@")[0]}
                      </span>
                    </span>
                    <span className="text-right text-fg-subtle">
                      {[
                        p.org_role ? `org ${p.org_role}` : "",
                        current ? "current" : p.is_system ? "" : "custom",
                        busy === id ? "signing in" : "",
                      ]
                        .filter(Boolean)
                        .join(", ")}
                    </span>
                  </button>
                </li>
              );
            })}
          </ul>
        </section>
      ))}
      {error ? (
        <p role="alert" className="text-small text-fg-muted">
          Switch failed: {error}
        </p>
      ) : null}
    </div>
  );
}
