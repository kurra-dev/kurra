/* eslint-disable lingui/no-unlocalized-strings -- gallery scene with fixture text, not product copy */
import { useState } from "react";

import { Button } from "@/components/button";
import { Chip } from "@/components/chip-scoped-label";
import { Link } from "@/components/link";

import {
  Popover,
  PopoverBody,
  PopoverClose,
  PopoverContent,
  PopoverDescription,
  PopoverFooter,
  PopoverTitle,
  PopoverTrigger,
  type PopoverBodyProps,
} from "./index";

export const triggerClass =
  "inline-flex h-5 cursor-pointer appearance-none items-center gap-1 rounded-control border border-border-default bg-bg-surface px-2 text-small-strong text-fg-muted focus-ring hover:bg-bg-subtle hover:text-fg-default data-[state=open]:border-brand data-[state=open]:bg-brand-tint data-[state=open]:text-fg-default";
const plain =
  "inline-flex h-control cursor-pointer items-center rounded-control border border-border-control bg-bg-surface px-3 text-body-medium text-fg-default focus-ring";

const ECOSYSTEMS = ["npm", "pypi", "maven", "cargo", "helm"] as const;

function ScopeList() {
  return (
    <ul className="grid list-none gap-1 p-0 m-0">
      {ECOSYSTEMS.map((name) => (
        <li key={name} className="flex min-h-row items-center gap-2 text-mono">
          <Chip mono>{name}</Chip>
          read
        </li>
      ))}
    </ul>
  );
}

/** Tab order: Before, trigger, After. The popover holds two links and a button. */
export function TabScene() {
  return (
    <div className="flex w-full flex-wrap items-center gap-3">
      <button type="button" className={plain}>
        Before
      </button>
      <Popover>
        <PopoverTrigger asChild>
          <button type="button" className={triggerClass}>
            +3
          </button>
        </PopoverTrigger>
        <PopoverContent>
          <PopoverTitle>Scopes on ci-deploy</PopoverTitle>
          <PopoverBody>
            <Link href="#registry">Registry settings</Link>
            <ScopeList />
          </PopoverBody>
          <PopoverFooter>
            <Link href="#upstreams">View upstreams</Link>
          </PopoverFooter>
        </PopoverContent>
      </Popover>
      <button type="button" className={plain}>
        After
      </button>
    </div>
  );
}

/** Body states with a close button. */
export function BodyScene({
  status,
}: {
  status: "ready" | "loading" | "error";
}) {
  const [tries, setTries] = useState(0);
  const body: PopoverBodyProps =
    status === "error"
      ? {
          status: "error",
          error: {
            message: `Could not load scopes (attempt ${tries + 1})`,
            onRetry: () => setTries((n) => n + 1),
          },
        }
      : status === "loading"
        ? { status: "loading" }
        : { status: "ready" };
  return (
    <Popover>
      <PopoverTrigger asChild>
        <button type="button" className={triggerClass}>
          +3
        </button>
      </PopoverTrigger>
      <PopoverContent aria-label="All scopes">
        <PopoverClose />
        <PopoverBody {...body}>
          <ScopeList />
        </PopoverBody>
      </PopoverContent>
    </Popover>
  );
}

/** A form popover: one field and a Save button. */
export function FormScene() {
  return (
    <Popover>
      <PopoverTrigger asChild>
        <button type="button" className={plain}>
          Rename
        </button>
      </PopoverTrigger>
      <PopoverContent variant="form" aria-label="Rename credential">
        <PopoverClose />
        <PopoverTitle>Rename credential</PopoverTitle>
        <PopoverDescription>
          Shown in Access and in audit logs.
        </PopoverDescription>
        <PopoverBody>
          <input
            aria-label="Credential name"
            defaultValue="ci-deploy"
            className="h-control w-full rounded-control border border-border-control bg-bg-surface px-3 text-body"
          />
        </PopoverBody>
        <PopoverFooter>
          <Button variant="secondary">Save</Button>
        </PopoverFooter>
      </PopoverContent>
    </Popover>
  );
}

/** Content taller than 60dvh with a long unbroken identifier. */
export function TallScene() {
  return (
    <Popover>
      <PopoverTrigger asChild>
        <button type="button" className={triggerClass}>
          +40
        </button>
      </PopoverTrigger>
      <PopoverContent aria-label="All versions">
        <PopoverBody>
          <ul className="m-0 grid list-none gap-1 p-0 text-mono">
            <li className="min-h-row">
              sha256:0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef
            </li>
            {Array.from({ length: 40 }, (_, i) => (
              <li key={i} className="flex min-h-row items-center">
                {`lodash-es 4.17.${i}`}
              </li>
            ))}
          </ul>
        </PopoverBody>
      </PopoverContent>
    </Popover>
  );
}

/** Trigger low on the page so the surface flips above. */
export function EdgeScene() {
  return (
    <div className="flex h-[70dvh] items-end">
      <Popover>
        <PopoverTrigger asChild>
          <button type="button" className={triggerClass}>
            +3
          </button>
        </PopoverTrigger>
        <PopoverContent aria-label="All scopes" align="end">
          <PopoverBody>
            <ScopeList />
          </PopoverBody>
        </PopoverContent>
      </Popover>
    </div>
  );
}
