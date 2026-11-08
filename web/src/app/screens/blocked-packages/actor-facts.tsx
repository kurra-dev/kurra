import { DescriptionListItem } from "@/components/description-list";

import {
  blockedBy,
  unblockedBy,
  type ActorCause,
  type ActorFact,
  type ActorFields,
  type ActorWho,
} from "./blocked-logic";
import { useBlockedMessages } from "./blocked-packages.messages";

/** The drawer's Blocked by and Unblocked by facts. */
export function ActorFacts({ entry }: { entry: ActorFields }) {
  const t = useBlockedMessages();
  const whoText = (who: ActorWho) =>
    who.kind === "person"
      ? who.label
      : who.kind === "policy"
        ? t.actorPolicy
        : who.kind === "automatic"
          ? t.actorAutomatic
          : t.actorNotRecorded;
  const causeText: Record<ActorCause, string> = {
    block_removed: t.causeBlockRemoved,
    exception: t.causeException,
    recheck: t.causeRecheck,
    auto_recheck_resolved: t.causeAutoRecheckResolved,
    auto_recheck_excepted: t.causeAutoRecheckExcepted,
    release_age: t.causeReleaseAge,
  };
  const fact = (f: ActorFact) =>
    f.cause ? (
      <span className="grid gap-1">
        <span className="wrap-anywhere">{whoText(f.who)}</span>
        <span className="text-small text-fg-muted">{causeText[f.cause]}</span>
      </span>
    ) : (
      <span className="wrap-anywhere">{whoText(f.who)}</span>
    );
  const unblocked = unblockedBy(entry);
  return (
    <>
      <DescriptionListItem term={t.factBlockedBy}>
        {fact(blockedBy(entry))}
      </DescriptionListItem>
      {unblocked ? (
        <DescriptionListItem term={t.factUnblockedBy}>
          {fact(unblocked)}
        </DescriptionListItem>
      ) : null}
    </>
  );
}
