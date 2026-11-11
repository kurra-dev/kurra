import { Badge } from "@/components/badge";
import { Tooltip, TooltipContent, TooltipTrigger } from "@/components/tooltip";

import type { MembersMessages } from "./members.messages";

/** Marks a membership the single sign-on rules granted; the tooltip names the connection. */
export function SsoGrantedTag({
  connection,
  messages: t,
}: {
  connection: string;
  messages: MembersMessages;
}) {
  return (
    <Tooltip kind="explanation" describedBy="always">
      <TooltipTrigger>
        <span
          tabIndex={0}
          data-slot="member-sso-granted"
          className="focus-ring-inset inline-flex rounded-control"
        >
          <Badge variant="outline">{t.ssoGranted}</Badge>
        </span>
      </TooltipTrigger>
      <TooltipContent>{t.ssoGrantedNote(connection)}</TooltipContent>
    </Tooltip>
  );
}
