import { useRef, useState } from "react";

import {
  EcosystemTile,
  ECOSYSTEM_NAMES,
  type Ecosystem,
} from "@/components/ecosystem-tile";

import {
  Combobox,
  ComboboxContent,
  ComboboxField,
  ComboboxInput,
  ComboboxItem,
} from "./index";

// Browser-only scenes for the Playwright cases: the real component with fake data.

const label = "text-body-strong text-fg-default";

export const ECOSYSTEM_IDS = Object.keys(ECOSYSTEM_NAMES) as Ecosystem[];

export function EcosystemScene({
  defaultValue = null,
  name,
  width,
}: {
  defaultValue?: string | null;
  name?: string;
  width?: number;
}) {
  return (
    <div className="grid w-full gap-1" style={width ? { width } : undefined}>
      <span className={label}>Ecosystem</span>
      <Combobox
        fieldName="Ecosystem"
        defaultValue={defaultValue}
        name={name}
        onValueChange={() => {}}
      >
        <ComboboxField>
          <ComboboxInput
            aria-label="Ecosystem"
            placeholder="Search ecosystems"
          />
        </ComboboxField>
        <ComboboxContent>
          {ECOSYSTEM_IDS.map((id) => (
            <ComboboxItem
              key={id}
              value={id}
              label={ECOSYSTEM_NAMES[id]}
              leading={<EcosystemTile ecosystem={id} variant="glyph" />}
            />
          ))}
        </ComboboxContent>
      </Combobox>
    </div>
  );
}

const ORGS = ["acme-corp", "globex", "initech"];
export const TENANTS = Array.from({ length: 1240 }, (_, i) => ({
  id: `t${i}`,
  name: `${["platform", "payments", "search", "growth", "infra"][i % 5]}-${String(i).padStart(4, "0")}`,
  organization: ORGS[i % 3]!,
}));

export type Results = {
  query: string;
  items: typeof TENANTS;
  total: number | undefined;
};

const NAMES = { tenant: "Tenant" } as const;

export function RemoteScene({
  latency = 400,
  fail = false,
}: {
  latency?: number;
  fail?: boolean;
}) {
  const [value, setValue] = useState<string | null>(null);
  const [status, setStatus] = useState<"ready" | "loading" | "error">("ready");
  const [results, setResults] = useState<Results>({
    query: "",
    items: TENANTS.slice(0, 6),
    total: undefined,
  });
  const last = useRef("");
  const run = (q: string) => {
    last.current = q;
    setStatus("loading");
    setTimeout(() => {
      if (last.current !== q) return;
      if (fail) {
        setStatus("error");
        return;
      }
      const all = TENANTS.filter((t) => t.name.includes(q.toLowerCase()));
      setResults({ query: q, items: all.slice(0, 50), total: all.length });
      setStatus("ready");
    }, latency);
  };
  return (
    <div className="grid w-full gap-1">
      <span className={label}>{NAMES.tenant}</span>
      <Combobox
        variant="remote"
        fieldName="Tenant"
        {...(status === "error"
          ? {
              status,
              error: {
                message: "Could not load tenants.",
                onRetry: () => run(last.current),
              },
            }
          : { status })}
        onSearch={run}
        resultsFor={results.query}
        total={results.total}
        value={value}
        onValueChange={setValue}
        recents={["t3", "t1"]}
      >
        <ComboboxField>
          <ComboboxInput aria-label="Tenant" placeholder="Search tenants" />
        </ComboboxField>
        <ComboboxContent>
          {results.items.map((t) => (
            <ComboboxItem
              key={t.id}
              value={t.id}
              label={t.name}
              mono
              secondary={t.organization}
            />
          ))}
        </ComboboxContent>
      </Combobox>
    </div>
  );
}

const LONG =
  "@acme-corp/platform-engineering-internal-design-system-components-react";

export function LongScene({ low = false }: { low?: boolean }) {
  return (
    <div
      className="grid w-60 gap-1"
      style={low ? { marginTop: 560, marginBottom: 400 } : undefined}
    >
      <span className={label}>Package</span>
      <Combobox fieldName="Package">
        <ComboboxField>
          <ComboboxInput aria-label="Package" placeholder="Search packages" />
        </ComboboxField>
        <ComboboxContent>
          {[
            "react",
            LONG,
            ...ECOSYSTEM_IDS.map((id) => ECOSYSTEM_NAMES[id]),
          ].map((n) => (
            <ComboboxItem key={n} value={n} label={n} mono />
          ))}
        </ComboboxContent>
      </Combobox>
    </div>
  );
}
