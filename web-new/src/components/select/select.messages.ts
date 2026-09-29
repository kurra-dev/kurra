/** The component owns no copy (CC-36): the consumer supplies every string. */
export type SelectMessages = Record<never, never>;

export const selectMessages: SelectMessages = {};
