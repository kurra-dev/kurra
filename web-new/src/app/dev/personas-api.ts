// Client for the dev persona endpoints (internal/devlogin). They exist only on a server built with
// `-tags devlogin`; anywhere else the list call 404s and the tools show a hint instead.
import { useEffect, useState } from "react";

export interface Persona {
  user_id: string;
  email: string;
  tenant_id: string;
  tenant_slug: string;
  tenant_name: string;
  org_name: string;
  role_name: string;
  is_system: boolean;
  /** Enterprise org-level role (owner, auditor, viewer); absent when none. */
  org_role?: string;
}

const CSRF_HEADER = "X-Kurra-Session";

/** The server has no persona endpoints (not a devlogin build). */
export class PersonasUnavailableError extends Error {
  constructor() {
    super("persona endpoints not available");
    this.name = "PersonasUnavailableError";
  }
}

export async function listPersonas(): Promise<Persona[]> {
  const res = await fetch("/oauth/devlogin/personas", {
    credentials: "include",
  });
  if (res.status === 404) throw new PersonasUnavailableError();
  if (!res.ok) throw new Error(`personas: HTTP ${res.status}`);
  try {
    const body = (await res.json()) as { data?: Persona[] };
    if (!Array.isArray(body.data)) throw new PersonasUnavailableError();
    return body.data;
  } catch (error) {
    // A non-JSON 200 is an SPA fallback page, not the endpoint.
    if (error instanceof PersonasUnavailableError) throw error;
    throw new PersonasUnavailableError();
  }
}

export async function switchPersona(
  persona: Pick<Persona, "user_id" | "tenant_id">,
): Promise<void> {
  const res = await fetch("/oauth/devlogin/switch", {
    method: "POST",
    credentials: "include",
    headers: { "Content-Type": "application/json", [CSRF_HEADER]: "1" },
    body: JSON.stringify({
      user_id: persona.user_id,
      tenant_id: persona.tenant_id,
    }),
  });
  if (!res.ok) throw new Error(`switch: HTTP ${res.status}`);
}

export type PersonasState =
  | { status: "loading" }
  | { status: "ready"; personas: Persona[] }
  | { status: "unavailable" }
  | { status: "error"; message: string };

/** Loads the persona list once `enabled` turns true. */
export function usePersonas(enabled = true): PersonasState {
  const [state, setState] = useState<PersonasState>({ status: "loading" });

  useEffect(() => {
    if (!enabled) return;
    let cancelled = false;
    listPersonas().then(
      (personas) => {
        if (!cancelled) setState({ status: "ready", personas });
      },
      (error: unknown) => {
        if (cancelled) return;
        setState(
          error instanceof PersonasUnavailableError
            ? { status: "unavailable" }
            : {
                status: "error",
                message: error instanceof Error ? error.message : String(error),
              },
        );
      },
    );
    return () => {
      cancelled = true;
    };
  }, [enabled]);

  return state;
}
