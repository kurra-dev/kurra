// Dev-only sign-in page: /dashboard-new/dev-signin.html on the Vite dev server. Lets you pick a persona
// before you have a session. Not an input of the production build (only index.html is), so it is never
// embedded in the Go binary.
import "@fontsource/geist/400.css";
import "@fontsource/geist/600.css";
import "./app.css";

import { StrictMode } from "react";
import { createRoot } from "react-dom/client";

import { PersonaList } from "./dev/persona-list";
import { APP_BASE } from "./lib/paths";

const rootEl = document.getElementById("root");
if (!rootEl) throw new Error("#root element not found");

createRoot(rootEl).render(
  <StrictMode>
    <main className="mx-auto flex max-w-md flex-col gap-4 p-6">
      <h1 className="text-fg-default [font:600_20px/1.2_var(--font-sans)]">
        Dev sign-in
      </h1>
      <PersonaList onSwitched={() => window.location.assign(`${APP_BASE}/`)} />
    </main>
  </StrictMode>,
);
