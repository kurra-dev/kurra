// Default English copy (CC-36). Modifier words, never glyphs (KBD-04). The separators are real text
// so a `reference` chord reads "Control plus K" to a screen reader.
export type KbdMessages = {
  modCtrl: string;
  modCmd: string;
  modShift: string;
  keyEnter: string;
  keyEsc: string;
  keyTab: string;
  keySpace: string;
  arrowUp: string;
  arrowDown: string;
  arrowLeft: string;
  arrowRight: string;
  chordSeparator: string;
  sequenceSeparator: string;
};

export const kbdMessages: KbdMessages = {
  modCtrl: "Ctrl",
  modCmd: "Cmd",
  modShift: "Shift",
  keyEnter: "Enter",
  keyEsc: "Esc",
  keyTab: "Tab",
  keySpace: "Space",
  arrowUp: "Up",
  arrowDown: "Down",
  arrowLeft: "Left",
  arrowRight: "Right",
  chordSeparator: "+",
  sequenceSeparator: "then",
};
