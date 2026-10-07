import { test as setup, expect } from "@playwright/test";

// Only ever run under KURRA_E2E_DEVLOGIN=1, against a server started
// with `make run DEVLOGIN=1` after `make devlogin-seed` — see
// playwright.config.ts's doc. Username/password mirror
// internal/devlogin/devlogin.go's Username/Password constants exactly;
// they're intentionally public fixed values, not secrets (see that
// file's doc), so duplicating them here costs nothing.
const authFile = "e2e/.auth/devlogin-state.json";

setup("authenticate via the dev-only login endpoint", async ({ request }) => {
  const response = await request.post("/oauth/devlogin/login", {
    data: {
      username: "dev@kurra.local",
      password: "kurra-dev-local-only-never-use-in-prod",
    },
  });
  expect(
    response.ok(),
    `dev login failed (${response.status()}): ${await response.text()} — did you run 'make devlogin-seed' and start the server with 'make run DEVLOGIN=1' (not 'make run')?`,
  ).toBeTruthy();
  await request.storageState({ path: authFile });
});
