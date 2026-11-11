import { useEffect, useId, useState } from "react";
import { useQuery } from "@tanstack/react-query";

import { meOptions } from "../lib/auth";
import type { Me } from "../lib/types";

import { PersonaList } from "./persona-list";

// An organization session has no tenant: it shows its organization role instead.
const personaLabel = (me: Me) =>
  me.tenant
    ? `${me.role} @ ${me.tenant.slug}`
    : `org ${me.org_role ?? "none"} @ ${me.organization.name}`;

/**
 * Dev-only floating switcher: sign in as a seeded persona (a system or custom role in some tenant) to see
 * the app as that user. The server enforces the role, so a forbidden route shows the real 403. Mounted
 * from main.tsx behind import.meta.env.DEV, so it is not in the production build.
 */
export function PersonaSwitcher() {
  const [open, setOpen] = useState(false);
  const panelId = useId();
  // Cache only: the router's beforeLoad already fetched it, and fetching here would trip the 401 redirect.
  const { data: me } = useQuery({ ...meOptions, enabled: false });

  useEffect(() => {
    if (!open) return;
    const onKey = (e: KeyboardEvent) => {
      if (e.key === "Escape") setOpen(false);
    };
    window.addEventListener("keydown", onKey);
    return () => window.removeEventListener("keydown", onKey);
  }, [open]);

  return (
    <div className="fixed bottom-3 left-3 z-toast flex flex-col items-start gap-2 text-small">
      {open ? (
        <div
          id={panelId}
          role="dialog"
          aria-label="Dev personas"
          className="flex max-h-[70vh] w-80 flex-col gap-3 overflow-auto rounded-control border border-border-default bg-bg-surface p-3 shadow-menu"
        >
          <p className="text-small-strong text-fg-default">
            Sign in as a persona
          </p>
          <PersonaList
            currentUserId={me?.user_id}
            currentTenantId={me?.tenant?.id}
            onSwitched={() => window.location.reload()}
          />
          {me ? (
            <details>
              <summary className="cursor-pointer text-fg-muted">
                Effective permissions ({me.permissions.length})
              </summary>
              <ul className="m-0 mt-1 list-none p-0 text-fg-muted [font:var(--font-mono)]">
                {me.permissions.map((p) => (
                  <li key={p}>{p}</li>
                ))}
              </ul>
            </details>
          ) : null}
        </div>
      ) : null}
      <button
        type="button"
        aria-expanded={open}
        aria-controls={open ? panelId : undefined}
        onClick={() => setOpen((v) => !v)}
        className="rounded-control border border-border-strong bg-bg-surface px-2 py-1 text-small-strong text-fg-default shadow-menu hover:bg-bg-subtle"
      >
        {me ? personaLabel(me) : "Dev personas"}
      </button>
    </div>
  );
}
