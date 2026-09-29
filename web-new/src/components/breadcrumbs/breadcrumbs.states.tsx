import { defineStates } from "@/gallery/types";
import { cn } from "@/lib/utils";

import { dropdownMenuItemVariants } from "../dropdown-menu";
import { Breadcrumbs, type BreadcrumbsRenderLink } from "./index";
import { menuClass, menuLinkClass } from "./breadcrumbs.variants";

const WIDTHS = [840, 1280];

const registry = { id: "registry", label: "Registry", href: "/registry" };
const upstreams = {
  id: "upstreams",
  label: "Upstreams",
  href: "/registry/upstreams",
};
const npmjs = { id: "npmjs", label: "npmjs", format: "identifier" as const };

// Marks the link the harness drives (hover, focus-visible); the specimen forces these with classes.
const target =
  (href: string): BreadcrumbsRenderLink =>
  ({ href: to, children, ...props }) => (
    <a
      href={to}
      {...props}
      {...(to === href ? { "data-visual-target": "" } : {})}
    >
      {children}
    </a>
  );

export const states = defineStates([
  {
    id: "default",
    label: "default",
    widths: WIDTHS,
    render: () => <Breadcrumbs items={[registry, upstreams, npmjs]} />,
  },
  {
    id: "hover",
    label: "hover",
    widths: WIDTHS,
    interaction: "hover",
    render: () => (
      <Breadcrumbs
        items={[registry, upstreams, npmjs]}
        renderLink={target(upstreams.href)}
      />
    ),
  },
  {
    id: "focus-visible",
    label: "focus-visible",
    widths: WIDTHS,
    interaction: "focus-visible",
    render: () => (
      <Breadcrumbs
        items={[registry, upstreams, npmjs]}
        renderLink={target(registry.href)}
      />
    ),
  },
  {
    id: "version-middle-truncated",
    label: "version, middle-truncated",
    widths: WIDTHS,
    render: () => (
      <Breadcrumbs
        items={[
          { id: "compliance", label: "Compliance", href: "/compliance" },
          {
            id: "governance",
            label: "Governance",
            href: "/compliance/governance",
          },
          { id: "pkg", label: "lodash-es 4.17.22", format: "version" },
        ]}
      />
    ),
  },
  {
    id: "deep-trail-collapsed",
    label: "deep trail collapsed (max 4 items)",
    widths: WIDTHS,
    render: () => (
      <Breadcrumbs
        items={[
          registry,
          upstreams,
          { id: "npmjs-page", label: "Packages", href: "/registry/packages" },
          { ...npmjs, href: "/registry/upstreams/npmjs" },
          { id: "credentials", label: "Credentials" },
        ]}
      />
    ),
  },
  {
    id: "loading-current-item",
    label: "loading current item",
    widths: WIDTHS,
    render: () => (
      <Breadcrumbs
        items={[
          { id: "access", label: "Access", href: "/access" },
          { id: "tokens", label: "Tokens", href: "/access/tokens" },
          { id: "token", label: "", status: "loading" },
        ]}
      />
    ),
  },
  {
    id: "collapse-menu-open",
    label: "collapse menu open",
    widths: WIDTHS,
    // The specimen draws the open menu statically in flow (it is portaled in production); same skin as the real content.
    render: () => (
      <div
        role="menu"
        aria-label="Hidden levels"
        className={cn(
          "flex flex-col border border-border-default bg-bg-raised shadow-menu",
          menuClass,
        )}
      >
        <a
          role="menuitem"
          href="/registry/upstreams"
          className={cn(dropdownMenuItemVariants(), menuLinkClass)}
        >
          Upstreams
        </a>
      </div>
    ),
  },
  // No specimen cell (the responsive demo is not a .state): opened from browser cases at chosen widths.
  {
    id: "responsive",
    label: "responsive",
    visual: false,
    render: () => <Breadcrumbs items={[registry, upstreams, npmjs]} />,
  },
  {
    id: "long-parent",
    label: "long parent",
    visual: false,
    render: () => (
      <Breadcrumbs
        items={[
          registry,
          {
            id: "long",
            label: "Internal mirror of the public npm registry",
            href: "/registry/upstreams/long",
          },
          npmjs,
        ]}
      />
    ),
  },
  {
    id: "long-current",
    label: "long current",
    visual: false,
    render: () => (
      <Breadcrumbs
        items={[
          registry,
          upstreams,
          {
            id: "digest",
            label: "sha256:9f2c41d0a7b3e41a9f2c41d0a7b3e41a9f2c41d0a7b3e41a",
            format: "version",
          },
        ]}
      />
    ),
  },
]);
