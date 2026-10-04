/// <reference types="vite/client" />

// Compiled by @lingui/vite-plugin: a translation catalog imports as its messages.
declare module "*.po" {
  import type { Messages } from "@lingui/core";
  export const messages: Messages;
}
