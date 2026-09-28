import { createFileRoute } from "@tanstack/react-router";

import { OrgActivity } from "@/screens/org/activity-panel";

export const Route = createFileRoute("/_authenticated/organization/activity")({
  component: OrgActivity,
});
