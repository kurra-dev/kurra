export type TextareaMessages = {
  characterCount: (count: number, limit: number) => string;
  limitReachedAnnouncement: string;
  overLimit: (excess: number) => string;
};

const number = new Intl.NumberFormat("en");
const plural = new Intl.PluralRules("en");

export const textareaMessages: TextareaMessages = {
  characterCount: (count, limit) =>
    `${number.format(count)} / ${number.format(limit)}`,
  limitReachedAnnouncement: "Character limit reached",
  overLimit: (excess) =>
    `${number.format(excess)} ${plural.select(excess) === "one" ? "character" : "characters"} too long`,
};
