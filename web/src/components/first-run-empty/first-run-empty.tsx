import {
  useCallback,
  useEffect,
  useMemo,
  useRef,
  useState,
  type ReactNode,
} from "react";

import { Banner } from "@/components/banner";
import { Button } from "@/components/button";
import { CodeBlock, type CodeLanguage } from "@/components/code-block";
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuTrigger,
} from "@/components/dropdown-menu";
import { Chip } from "@/components/chip-scoped-label";
import { Icon } from "@/components/icon";
import { InlineAlert } from "@/components/inline-alert";
import { Link } from "@/components/link";
import {
  Panel,
  PanelBody,
  PanelHeader,
  PanelTitle,
  usePanelMessages,
} from "@/components/panel";
import { Skeleton } from "@/components/skeleton";
import {
  Tabs,
  TabsContent,
  TabsList,
  TabsTrigger,
  partitionTabs,
} from "@/components/tabs";
import { useAnnounce, useControllableState, useMergedRef } from "@/hooks";
import { cn } from "@/lib/utils";

import {
  useFirstRunEmptyMessages,
  type FirstRunEmptyMessages,
} from "./first-run-empty.messages";
import {
  deriveFirstRunSteps,
  deriveFirstRunView,
  selectFirstRunClients,
  type FirstRunAction,
  type FirstRunClient,
  type FirstRunControls,
  type FirstRunProgress,
  type FirstRunStatus,
  type FirstRunStepId,
  type FirstRunStepStatus,
} from "./first-run-empty.model";
import {
  actionClass,
  buttonFillClass,
  badgeVariants,
  bodyClass,
  clientClass,
  codeClass,
  descriptionVariants,
  endpointClass,
  headerAsideClass,
  headerClass,
  linkClass,
  progressClass,
  rootClass,
  skeletonBodyClass,
  skeletonRowClass,
  stepClass,
  stepsClass,
  tabBarClass,
  moreClass,
  tabListClass,
  titleVariants,
} from "./first-run-empty.variants";

import type { ComponentProps } from "react";

export type FirstRunEmptyProps = Omit<ComponentProps<"div">, "children"> &
  FirstRunStatus & {
    progress: FirstRunProgress;
    client?: string | null;
    defaultClient?: string | null;
    onClientChange?: (ecosystem: string | null) => void;
    actions: { addUpstream: FirstRunAction; createToken: FirstRunAction };
    denied?: Partial<
      Record<"add-upstream" | "create-token", { requires: string }>
    >;
    /** A step whose page does not exist yet: its button is unavailable with this reason and the done state has no link. */
    unavailable?: Partial<
      Record<"add-upstream" | "create-token", { reason: string }>
    >;
    clients: readonly FirstRunClient[];
    upstreamEcosystems?: readonly string[];
    scope: ReactNode;
    endpoint: string;
    doneSummary?: Partial<Record<FirstRunStepId, ReactNode>>;
    onError?: (error: unknown) => void;
    messages?: Partial<FirstRunEmptyMessages>;
  };

const STEP_IDS: readonly FirstRunStepId[] = [
  "add-upstream",
  "create-token",
  "point-client",
];
const LANGUAGES: readonly CodeLanguage[] = [
  "shell",
  "ini",
  "toml",
  "xml",
  "json",
  "yaml",
  "hcl",
  "text",
];
const asLanguage = (value: string): CodeLanguage =>
  (LANGUAGES as readonly string[]).includes(value)
    ? (value as CodeLanguage)
    : "text";

function StepBadge({
  status,
  number,
}: {
  status: FirstRunStepStatus;
  number: number;
}) {
  return (
    <span
      aria-hidden="true"
      data-slot="first-run-badge"
      className={badgeVariants({ status })}
    >
      {status === "complete" ? <Icon name="check" size={12} /> : number}
    </span>
  );
}

/** The onboarding checklist a tenant sees before it has a working client (FRE-01 to FRE-10). */
export function FirstRunEmpty({
  progress,
  status = "ready",
  error,
  client,
  defaultClient,
  onClientChange,
  actions,
  denied,
  unavailable,
  clients,
  upstreamEcosystems = [],
  scope,
  endpoint,
  doneSummary,
  onError: _onError,
  messages,
  className,
  ref,
  ...rest
}: FirstRunEmptyProps) {
  void _onError;
  const panelMessages = usePanelMessages();
  const text: FirstRunEmptyMessages = {
    ...useFirstRunEmptyMessages(),
    ...messages,
  };
  const progressText = useRef(text.progress);
  progressText.current = text.progress;
  const announce = useAnnounce();
  const own = useRef<HTMLDivElement>(null);
  const merged = useMergedRef<HTMLDivElement>(own, ref);
  const titleRef = useRef<HTMLHeadingElement>(null);
  const stepTitles = useRef(new Map<FirstRunStepId, HTMLElement>());

  // "At mount" is the first ready render: a loading view has no counts yet.
  const [atMount, setAtMount] = useState<FirstRunProgress | null>(null);
  if (atMount === null && status === "ready") setAtMount(progress);
  const view =
    atMount === null ? "full" : deriveFirstRunView(progress, atMount);

  const steps = deriveFirstRunSteps(progress);
  const done = steps.filter((s) => s.status === "complete").length;

  const prevDone = useRef(done);
  useEffect(() => {
    if (prevDone.current !== done) {
      prevDone.current = done;
      announce(progressText.current(done, STEP_IDS.length), {
        politeness: "polite",
        key: "first-run-empty:progress",
      });
    }
  }, [done, announce]);

  const { visible, more } = useMemo(
    () => selectFirstRunClients(clients, upstreamEcosystems),
    [clients, upstreamEcosystems],
  );
  const usable = useMemo(() => [...visible, ...more], [visible, more]);
  const [selected, setSelected] = useControllableState<string | null>({
    value: client,
    defaultValue: defaultClient,
    fallback: usable[0]?.ecosystem ?? null,
    onChange: onClientChange,
    // eslint-disable-next-line lingui/no-unlocalized-strings -- developer-facing name in console warnings
    name: "FirstRunEmpty client",
  });
  const active = usable.find((c) => c.ecosystem === selected) ?? usable[0];
  const { visible: shownIds, overflow: overflowIds } = partitionTabs(
    usable.map((c) => c.ecosystem),
    active?.ecosystem ?? null,
    more.length,
  );
  const byId = new Map(usable.map((c) => [c.ecosystem, c]));

  const controls: FirstRunControls = useMemo(
    () => ({
      focusStep: (id) => stepTitles.current.get(id)?.focus(),
    }),
    [],
  );
  const setTitle = useCallback(
    (id: FirstRunStepId) => (el: HTMLElement | null) => {
      if (el) stepTitles.current.set(id, el);
      else stepTitles.current.delete(id);
    },
    [],
  );

  if (view === "hidden") return null;

  const common = {
    ...rest,
    ref: merged,
    "data-slot": "first-run-empty",
    "data-variant": view,
  };

  if (view === "compact") {
    return (
      <div {...common} className={cn(rootClass, className)}>
        <Banner
          tone="info"
          scope={typeof scope === "string" ? scope : endpoint}
        >
          {text.firstPackageCached}
        </Banner>
      </div>
    );
  }

  const loading = status === "loading";
  const failed = status === "error";

  const actionFor = (id: FirstRunStepId, current: boolean, status_: string) => {
    if (id === "point-client") return null;
    const action =
      id === "add-upstream" ? actions.addUpstream : actions.createToken;
    const label = text.stepTitle(id);
    const gone = unavailable?.[id];
    if (status_ === "complete") {
      if (gone) return null;
      return (
        <span data-slot="first-run-action" className={linkClass}>
          <Link href={action.doneHref}>
            {id === "add-upstream" ? text.viewUpstreams : text.viewTokens}
          </Link>
        </span>
      );
    }
    const deny = denied?.[id];
    const reason = deny
      ? text.requires(deny.requires)
      : gone
        ? gone.reason
        : status_ === "upcoming"
          ? text.lockedNeeds(id).replace(/\.$/, "")
          : null;
    return (
      <span data-slot="first-run-action" className={actionClass}>
        <Button
          variant={current ? "primary" : "secondary"}
          className={buttonFillClass}
          unavailable={reason ? { reason } : undefined}
          onClick={() => action.onSelect(controls)}
        >
          {label}
        </Button>
      </span>
    );
  };

  const stepText = (id: FirstRunStepId, status_: FirstRunStepStatus) => {
    if (status_ === "complete") {
      const summary = doneSummary?.[id];
      return (
        <>
          {text.doneLabel}.{summary ? <> {summary}.</> : null}
        </>
      );
    }
    if (status_ === "upcoming") {
      return id === "point-client"
        ? `${text.lockedNeeds(id)} ${text.stepDescription(id)}`
        : text.lockedNeeds(id);
    }
    return text.stepDescription(id);
  };

  const clientBlock = (
    <div data-slot="first-run-client" className={clientClass}>
      <div className={endpointClass}>
        {text.endpointLabel}
        <Chip mono>{endpoint}</Chip>
      </div>
      {usable.length > 0 && active ? (
        <Tabs
          variant="panel"
          value={active.ecosystem}
          onValueChange={(v) => setSelected(v)}
        >
          <div className={tabBarClass}>
            <TabsList
              aria-label={text.stepTitle("point-client")}
              className={tabListClass}
            >
              {shownIds.map((id) => (
                <TabsTrigger key={id} value={id}>
                  {byId.get(id)?.label}
                </TabsTrigger>
              ))}
            </TabsList>
            {overflowIds.length > 0 ? (
              <DropdownMenu>
                <DropdownMenuTrigger asChild>
                  <Button
                    variant="ghost"
                    trailing="chevron"
                    className={moreClass}
                  >
                    {text.moreLabel}
                  </Button>
                </DropdownMenuTrigger>
                <DropdownMenuContent align="end">
                  {overflowIds.map((id) => (
                    <DropdownMenuItem key={id} onSelect={() => setSelected(id)}>
                      {byId.get(id)?.label}
                    </DropdownMenuItem>
                  ))}
                </DropdownMenuContent>
              </DropdownMenu>
            ) : null}
          </div>
          {usable.map((c) => (
            <TabsContent key={c.ecosystem} value={c.ecosystem}>
              <div className={codeClass}>
                <CodeBlock
                  label={c.label}
                  code={c.command}
                  language={asLanguage(c.language)}
                  lineNumbers="off"
                  defaultWrap={false}
                  showWrapToggle={false}
                />
              </div>
            </TabsContent>
          ))}
        </Tabs>
      ) : null}
      {steps[2].status === "current" ? (
        <InlineAlert tone="info">{text.verifyHint}</InlineAlert>
      ) : null}
    </div>
  );

  return (
    <div
      {...common}
      data-loading={loading ? "" : undefined}
      aria-busy={loading ? true : undefined}
      className={cn(rootClass, className)}
    >
      <Panel variant="flush">
        <PanelHeader className={headerClass}>
          <PanelTitle ref={titleRef} tabIndex={-1}>
            {text.panelTitle}
          </PanelTitle>
          <span className={headerAsideClass}>
            <span data-slot="first-run-progress" className={progressClass}>
              {text.progress(done, STEP_IDS.length)}
            </span>
            <Chip mono>{scope}</Chip>
          </span>
        </PanelHeader>
        <PanelBody>
          {loading ? (
            <div aria-hidden="true" className={stepsClass}>
              {STEP_IDS.map((id) => (
                <div key={id} className={skeletonRowClass}>
                  <Skeleton variant="tile" className="rounded-pill" />
                  <div className={skeletonBodyClass}>
                    <Skeleton style={{ width: "30%" }} />
                    <Skeleton style={{ width: "60%" }} />
                  </div>
                  <Skeleton variant="block" className="w-24" />
                </div>
              ))}
            </div>
          ) : failed && error ? (
            <div className="p-4">
              <InlineAlert
                tone="error"
                insertion="after-action"
                className="animate-none!"
                action={
                  error.onRetry
                    ? {
                        label: panelMessages.retryLabel,
                        onClick: () => {
                          error.onRetry?.();
                          titleRef.current?.focus();
                        },
                      }
                    : undefined
                }
              >
                {error.message}
              </InlineAlert>
            </div>
          ) : (
            <ol data-slot="first-run-steps" className={stepsClass}>
              {steps.map((step, i) => {
                const deny =
                  step.id === "point-client" ? undefined : denied?.[step.id];
                return (
                  <li
                    key={step.id}
                    data-slot="first-run-step"
                    data-state={step.status}
                    aria-current={
                      step.status === "current" ? "step" : undefined
                    }
                    className={stepClass}
                  >
                    <StepBadge status={step.status} number={i + 1} />
                    <div className={bodyClass}>
                      <h3
                        ref={setTitle(step.id)}
                        tabIndex={-1}
                        className={titleVariants({ status: step.status })}
                      >
                        {text.stepTitle(step.id)}
                      </h3>
                      <span
                        className={descriptionVariants({
                          status: step.status === "upcoming" ? "off" : "on",
                        })}
                      >
                        {stepText(step.id, step.status)}
                      </span>
                      {deny ? (
                        <>
                          <span className={descriptionVariants({})}>
                            {text.requires(deny.requires)}
                          </span>
                          <span className={descriptionVariants({})}>
                            {text.askAdmin}
                          </span>
                        </>
                      ) : null}
                    </div>
                    {actionFor(step.id, step.status === "current", step.status)}
                    {step.id === "point-client" ? clientBlock : null}
                  </li>
                );
              })}
            </ol>
          )}
        </PanelBody>
      </Panel>
    </div>
  );
}
