import type { SecretCopyScopeProps } from "./copy-control.types";
import { SecretScope } from "./secret-scope";

/** Mounted only by the creation dialog: the one place a secret may be copied (CPY-07). */
export function SecretCopyScope({ children }: SecretCopyScopeProps) {
  return <SecretScope value={true}>{children}</SecretScope>;
}
