// Panel skin comes from `dialog`; its motion string is not exported, so it is repeated here.
export const confirmMotion =
  "transition-[opacity,translate] duration-slow ease-out starting:translate-y-2 starting:opacity-0 @max-cq-sm/vp:starting:translate-y-[100dvh] motion-reduce:transition-none motion-reduce:starting:translate-y-0 motion-reduce:starting:opacity-100";

export const headerClass =
  "flex min-h-[56px] items-start gap-3 px-6 py-4 @max-cq-sm/vp:p-4 @max-cq-sm/vp:[[data-short]_&]:min-h-12 @max-cq-sm/vp:[[data-short]_&]:px-4 @max-cq-sm/vp:[[data-short]_&]:py-2";

export const titleClass = "m-0 text-sub text-fg-default wrap-anywhere";
export const scopeClass =
  "mt-1 flex flex-wrap items-center gap-2 text-small text-fg-muted";
export const effectClass = "grid gap-2";
export const consequencesClass = "m-0 list-disc pl-5 text-fg-muted";
export const helpClass = "m-0 mt-1 text-small text-fg-muted wrap-anywhere";
export const matchClass =
  "m-0 mt-1 flex items-center gap-2 text-small text-verdict-allow";
