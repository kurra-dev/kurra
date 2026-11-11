import type { ReactNode } from "react";
import { useRouter, type ErrorComponentProps } from "@tanstack/react-router";

import { AppLayout } from "../../layout/app-layout";
import { AuthProvider, useMeQuery } from "../../lib/auth";
import { isOutage } from "../../lib/api";
import { ForbiddenError, isNoTenant } from "../../lib/guards";
import {
  ForbiddenPage,
  NoTenantPage,
  NotFoundPage,
  ServerErrorPage,
  UnauthorizedPage,
  UnavailablePage,
} from "./pages";
import { statusOf } from "./status";

/**
 * The router's default error component: an error thrown while loading or rendering a route becomes the status page
 * for its status. Below the application layout it draws in the frame; above it, on the bare canvas.
 */
export function RouteError({ error, reset }: ErrorComponentProps) {
  const router = useRouter();
  switch (statusOf(error)) {
    case 401:
      return <UnauthorizedPage />;
    case 403:
      // The route guard and the server (403 no_tenant) agree: a session without a tenant on a tenant page.
      if (isNoTenant(error)) return <NoTenantPage />;
      return error instanceof ForbiddenError ? (
        <ForbiddenPage navId={error.navId} permission={error.permission} />
      ) : (
        <ForbiddenPage />
      );
    case 404:
      return <NotFoundPage />;
    case 503:
      return (
        <UnavailablePage
          onRetry={() => {
            reset();
            void router.invalidate();
          }}
        />
      );
    default:
      return <ServerErrorPage error={error} />;
  }
}

/** Not found below a layout: draws in whatever chrome the layout provides. */
export function NotFoundRoute() {
  return <NotFoundPage />;
}

/**
 * The root's not found component: an address that matches no route, so no layout guard has run. A signed in
 * person gets the page inside the application frame; anyone else gets the bare canvas.
 */
export function RootNotFound() {
  const me = useMeQuery();
  if (me.isPending) return null;
  if (me.data) {
    return (
      <AuthProvider me={me.data}>
        <AppLayout>
          <NotFoundPage />
        </AppLayout>
      </AuthProvider>
    );
  }
  return <NotFoundPage chrome="bare" />;
}

/**
 * For a page's own query: when the whole backend looks down (502, 503, 504 or no answer) show the unavailable
 * page, else the page's own error UI.
 *
 *   <OutageGate error={query.error} onRetry={() => void query.refetch()}>
 *     {existing error state}
 *   </OutageGate>
 */
export function OutageGate({
  error,
  onRetry,
  children,
}: {
  error: unknown;
  onRetry?: () => void;
  children?: ReactNode;
}) {
  return isOutage(error) ? <UnavailablePage onRetry={onRetry} /> : children;
}
