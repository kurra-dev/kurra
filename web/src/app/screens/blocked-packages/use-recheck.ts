import { useToast } from "@/components/toast";

import { useRecheckBlockedArtifact } from "../../lib/queries/blocked-artifacts";
import { useBlockedMessages } from "./blocked-packages.messages";

/** Re-checks one entry and says how it came out; shared by the drawer button and the row menu. */
export function useRecheckAction(tenantID: string) {
  const t = useBlockedMessages();
  const toast = useToast();
  const recheck = useRecheckBlockedArtifact(tenantID);
  return {
    pending: recheck.isPending,
    run: (id: string) =>
      recheck.mutate(id, {
        onSuccess: (updated) =>
          toast.success(
            updated.status === "resolved"
              ? t.recheckResolvedToast
              : updated.status === "excepted"
                ? t.recheckExceptedToast
                : t.recheckActiveToast,
          ),
        onError: () => toast.error(t.recheckFailedToast),
      }),
  };
}
