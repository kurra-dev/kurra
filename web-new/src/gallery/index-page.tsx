import { useEffect, useState } from "react";

import { harnessUrl } from "./params";
import { loadAllStates } from "./registry";
import { DEFAULT_THEMES, DEFAULT_WIDTHS, type StateDef } from "./types";

/** `/`: every component and state, with links to the isolated harness and the compare page. */
export function IndexPage() {
  const [all, setAll] = useState<Record<string, StateDef[]> | null>(null);
  useEffect(() => {
    void loadAllStates().then(setAll);
  }, []);
  const slugs = all ? Object.keys(all) : [];
  return (
    <main className="gx-page">
      <h1>kurra component gallery</h1>
      <p>
        {all
          ? `${slugs.length} components, ${Object.values(all).flat().length} states.`
          : "Loading."}{" "}
        Harness URL:{" "}
        <code>
          /?c=&lt;slug&gt;&amp;s=&lt;stateId&gt;&amp;theme=light|dark&amp;w=&lt;px&gt;&amp;density=&amp;pointer=
        </code>
      </p>
      {slugs.map((slug) => (
        <section
          key={slug}
          aria-labelledby={`h-${slug}`}
          className="grid gap-2"
        >
          <h2 id={`h-${slug}`}>{slug}</h2>
          <ul className="gx-list">
            {(all?.[slug] ?? []).map((s) => {
              const theme = (s.themes ?? DEFAULT_THEMES)[0] ?? "light";
              const w = (s.widths ?? DEFAULT_WIDTHS)[0] ?? 840;
              return (
                <li key={s.id}>
                  <a
                    href={harnessUrl({ c: slug, s: s.id, theme, w, lbl: true })}
                  >
                    {s.label}
                  </a>
                  {s.visual === false ? null : (
                    <>
                      {" "}
                      <a
                        href={`/compare.html?c=${slug}&s=${s.id}`}
                        aria-label={`Compare ${s.label}`}
                      >
                        (compare)
                      </a>
                    </>
                  )}
                </li>
              );
            })}
          </ul>
        </section>
      ))}
    </main>
  );
}
