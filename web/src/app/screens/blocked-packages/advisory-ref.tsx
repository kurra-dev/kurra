import { Link } from "@/components/link";

import type { ReferenceView } from "./blocked-logic";
import { useBlockedMessages } from "./blocked-packages.messages";

/** One advisory: its id (a new-tab link when the server gave one), then its title and severity when known. */
export function AdvisoryRef({ reference }: { reference: ReferenceView }) {
  const t = useBlockedMessages();
  const detail = reference.title
    ? reference.severity
      ? t.advisoryWithSeverity(reference.title, reference.severity)
      : reference.title
    : reference.severity;
  return (
    <span className="inline-flex flex-wrap items-baseline gap-x-2">
      {reference.href ? (
        <Link
          href={reference.href}
          external
          mono
          aria-label={t.advisoryLinkLabel(reference.id)}
        >
          {reference.id}
        </Link>
      ) : (
        <span className="font-mono">{reference.id}</span>
      )}
      {detail ? <span>{detail}</span> : null}
    </span>
  );
}
