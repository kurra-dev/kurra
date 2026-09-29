// Default English copy (CC-36).
export type TimelineMessages = {
  today: string;
  yesterday: string;
  workloadIdentityLabel: string;
  detailsLabel: string;
  loadMoreLabel: string;
  emptyLabel: string;
  retryLabel: string;
  loadingLabel: string;
  justNow: string;
  ago: (n: number, unit: "m" | "h" | "d") => string;
  eventLabel: (e: {
    actor: string;
    verb: string;
    object: string;
    verdict?: string;
  }) => string;
};

export const timelineMessages: TimelineMessages = {
  today: "Today",
  yesterday: "Yesterday",
  workloadIdentityLabel: "Workload identity",
  detailsLabel: "Details",
  loadMoreLabel: "Load more",
  emptyLabel: "No activity yet",
  retryLabel: "Retry",
  loadingLabel: "Loading",
  justNow: "just now",
  ago: (n, unit) => `${n}${unit} ago`,
  eventLabel: ({ actor, verb, object, verdict }) =>
    `${actor} ${verb} ${object}${verdict ? `, ${verdict}` : ""}`,
};
