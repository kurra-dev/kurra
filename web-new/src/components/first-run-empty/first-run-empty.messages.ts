// Default English copy (CC-36). The three descriptions stay at 90 characters or fewer (FRE-01).
import type { FirstRunStepId } from "./first-run-empty.model";

export type FirstRunEmptyMessages = {
  panelTitle: string;
  progress: (done: number, total: number) => string;
  stepTitle: (id: FirstRunStepId) => string;
  stepDescription: (id: FirstRunStepId) => string;
  lockedNeeds: (id: FirstRunStepId) => string;
  doneLabel: string;
  viewUpstreams: string;
  viewTokens: string;
  requires: (permission: string) => string;
  askAdmin: string;
  endpointLabel: string;
  verifyHint: string;
  moreLabel: string;
  firstPackageCached: string;
};

const TITLES: Record<FirstRunStepId, string> = {
  "add-upstream": "Add upstream",
  "create-token": "Create token",
  "point-client": "Point your client",
};

const DESCRIPTIONS: Record<FirstRunStepId, string> = {
  "add-upstream": "Connect a public registry such as npmjs or PyPI.",
  "create-token": "Give your client and CI a scoped, expiring token.",
  "point-client": "Commands below use your tenant endpoint.",
};

const NEEDS: Record<FirstRunStepId, string> = {
  "add-upstream": "",
  "create-token": "Needs an upstream.",
  "point-client": "Needs a token.",
};

export const firstRunEmptyMessages: FirstRunEmptyMessages = {
  panelTitle: "Get started",
  progress: (done, total) => `${done} of ${total} done`,
  stepTitle: (id) => TITLES[id],
  stepDescription: (id) => DESCRIPTIONS[id],
  lockedNeeds: (id) => NEEDS[id],
  doneLabel: "Done",
  viewUpstreams: "View upstreams",
  viewTokens: "View tokens",
  requires: (permission) => `Requires ${permission}`,
  askAdmin: "Ask an organization admin",
  endpointLabel: "Tenant endpoint",
  verifyHint: "Run one install through the endpoint. It appears in Activity.",
  moreLabel: "More",
  firstPackageCached: "Your first package was cached",
};
