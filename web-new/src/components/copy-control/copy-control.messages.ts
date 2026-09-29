import type { CopyControlMessages } from "./copy-control.types";

const sentence = (text: string) => text.charAt(0).toUpperCase() + text.slice(1);

export const copyControlMessages: CopyControlMessages = {
  copyLabel: (noun) => `Copy ${noun}`,
  copyShort: "Copy",
  copiedLabel: "Copied",
  copiedAnnouncement: (noun) => `${sentence(noun)} copied`,
  failedAnnouncement: (noun) => `Couldn't copy ${noun}`,
  failedText: (shortcut) =>
    `Couldn't copy. Select the value and press ${shortcut}.`,
  shortcutApple: "Cmd C",
  shortcutOther: "Ctrl C",
};
