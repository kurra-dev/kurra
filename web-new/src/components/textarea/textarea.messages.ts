import { numberFormat, pluralRules } from "@/lib/i18n";

export type TextareaMessages = {
  characterCount: (count: number, limit: number) => string;
  limitReachedAnnouncement: string;
  overLimit: (excess: number) => string;
};

const number = numberFormat();
const plural = pluralRules();

export const textareaMessages: TextareaMessages = {
  characterCount: (count, limit) =>
    `${number.format(count)} / ${number.format(limit)}`,
  limitReachedAnnouncement: "Character limit reached",
  overLimit: (excess) =>
    `${number.format(excess)} ${plural.select(excess) === "one" ? "character" : "characters"} too long`,
};
