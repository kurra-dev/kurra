import { useLayoutEffect } from "react";

/** Sets the browser tab's title while the calling screen is mounted, and puts the previous one back when it goes. */
export function useDocumentTitle(title: string) {
  useLayoutEffect(() => {
    const previous = document.title;
    document.title = title;
    return () => {
      document.title = previous;
    };
  }, [title]);
}
