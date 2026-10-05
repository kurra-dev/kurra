import { createContext, useContext } from "react";

export type ErrorChrome = "bare" | "shell";

const ShellChromeContext = createContext(false);

/**
 * Mounted by the layout that renders the application frame. An error page below it draws in the frame's
 * content area (the menu stays usable); anywhere else it draws on a bare canvas with the logo only.
 */
export const ShellChromeProvider = ShellChromeContext.Provider;

export function useErrorChrome(): ErrorChrome {
  return useContext(ShellChromeContext) ? "shell" : "bare";
}
