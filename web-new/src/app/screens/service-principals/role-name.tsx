import { InAppLink } from "../../layout/links";

/** A role's display name, a link to its page on the Roles page when it can be opened, else plain text. */
export function RoleName({
  label,
  href,
}: {
  label: string;
  href: string | undefined;
}) {
  return href ? <InAppLink href={href}>{label}</InAppLink> : <>{label}</>;
}
