import { createFileRoute } from "@tanstack/react-router";

import { BucketScreen } from "@/screens/bucket";

export const Route = createFileRoute("/_authenticated/bucket")({
  component: BucketScreen,
});
