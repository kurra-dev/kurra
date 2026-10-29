import type { ReactNode } from "react";

import { CodeBlock, type CodeBlockTab } from "@/components/code-block";

import { useRegistryCommonMessages } from "./registry-common.messages";

/**
 * The client commands in a registry's details panel, under one heading for hosted registries and mirrors alike. `children`
 * are the notes that go with them.
 */
export function ConnectSection({
  tabs,
  children,
}: {
  tabs: CodeBlockTab[];
  children?: ReactNode;
}) {
  const t = useRegistryCommonMessages();
  return (
    <section className="grid gap-2" aria-labelledby="registry-connect">
      <h3
        id="registry-connect"
        className="m-0 text-body-strong text-fg-default"
      >
        {t.connectTitle}
      </h3>
      <CodeBlock
        variant="tabbed"
        tabs={tabs}
        tabsLabel={t.connectLabel}
        lineNumbers="off"
      />
      {children}
    </section>
  );
}
