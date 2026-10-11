// Where this app is served: the Go server's mount (internal/api/spa.go), vite.app.config.ts `base`, the router
// basepath and the playwright base URL all derive from this one value.
export const APP_BASE = "/dashboard";

// The address this app had before it moved to APP_BASE. The server redirects it, and sign-in still accepts it
// as a return address so a cookie or link made before the move keeps working. Remove with that redirect.
export const LEGACY_APP_BASE = "/dashboard-new";
