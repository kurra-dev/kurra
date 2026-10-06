import "@fontsource/geist/400.css";
import "@fontsource/geist/500.css";
import "@fontsource/geist/600.css";
import "@fontsource/geist-mono/400.css";
import "@fontsource/geist-mono/500.css";
import "./app.css";

import { StrictMode, Suspense, lazy } from "react";
import { createRoot } from "react-dom/client";
import { RouterProvider } from "@tanstack/react-router";

import { I18nProvider } from "@/lib/i18n";

import { createQueryClient } from "./lib/query-client";
import { QueryProviders } from "./providers";
import { createAppRouter } from "./router";

// Dev persona switcher; the constant condition lets the production build drop it and its chunk.
const DevTools = import.meta.env.DEV ? lazy(() => import("./dev")) : null;

const queryClient = createQueryClient();
const router = createAppRouter(queryClient);

const rootEl = document.getElementById("root");
if (!rootEl) throw new Error("#root element not found");

createRoot(rootEl).render(
  <StrictMode>
    {/* `?locale=` forces a locale for QA and e2e (`en-XA` is the pseudo-locale); otherwise saved choice, then the browser's languages. */}
    <I18nProvider
      locale={new URLSearchParams(location.search).get("locale") ?? undefined}
    >
      <QueryProviders client={queryClient}>
        <RouterProvider router={router} />
        {DevTools ? (
          <Suspense fallback={null}>
            <DevTools />
          </Suspense>
        ) : null}
      </QueryProviders>
    </I18nProvider>
  </StrictMode>,
);
