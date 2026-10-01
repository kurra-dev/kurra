import { useEffect, useState } from "react";

/** What is typed in a search box while the URL holds the committed value; follows the URL when it changes elsewhere. */
export function useDraft(committed: string): [string, (v: string) => void] {
  const [draft, setDraft] = useState(committed);
  useEffect(() => setDraft(committed), [committed]);
  return [draft, setDraft];
}
