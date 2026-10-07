import type { ReactNode } from "react";

// Medium weight in the default text color: enough to set a name apart from muted running text, not a heading.
const nameClass = "font-medium text-fg-default";

/**
 * A tenant's name inside running text, set apart from the words around it so a name such as "Default" doesn't read as
 * an ordinary word. The sentence names it a tenant too ("the Default tenant").
 */
export function TenantName({ children }: { children?: ReactNode }) {
  return (
    <span data-slot="tenant-name" className={nameClass}>
      {children}
    </span>
  );
}

/** An organization's name inside running text, the same way ("the Acme organization"). */
export function OrganizationName({ children }: { children?: ReactNode }) {
  return (
    <span data-slot="organization-name" className={nameClass}>
      {children}
    </span>
  );
}
