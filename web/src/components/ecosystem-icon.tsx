import { siNpm, siPypi, siNuget, siGo, siRust, siApachemaven, siDocker, siHelm, siDebian, siTerraform, siComposer, siRedhat, siRubygems } from "simple-icons";

import { cn } from "@/lib/utils";
import { Badge, type BadgeProps } from "@/components/ui/badge";

// Real brand marks for every ecosystem kurra mirrors, keyed by the
// lowercase string the server sends (registry.Artifact.Ecosystem and
// friends) — not every ecosystem has its own simple-icons entry (cargo
// has no separate icon from the Rust language itself; apt has none
// distinct from Debian, the distro whose package format it is; rpm
// likewise maps to Red Hat), so those map to the closest real brand mark instead of nothing.
const ECOSYSTEM_ICONS: Record<string, { path: string; title: string }> = {
  npm: siNpm,
  pypi: siPypi,
  nuget: siNuget,
  go: siGo,
  cargo: siRust,
  maven: siApachemaven,
  docker: siDocker,
  helm: siHelm,
  apt: siDebian,
  terraform: siTerraform,
  composer: siComposer,
  rpm: siRedhat,
  rubygems: siRubygems,
};

// EcosystemIcon renders ecosystem's real brand mark — currentColor, not
// each brand's own hex, so it inherits whatever text color its container
// (usually a Badge) is already using rather than clashing with it or
// disappearing on a dark background (Rust's mark, standing in for
// cargo, is pure black — see ECOSYSTEM_ICONS). Renders nothing for an
// ecosystem with no mapped icon, so a caller showing raw ecosystem text
// alongside this degrades to just that text, exactly today's behavior.
export function EcosystemIcon({
  ecosystem,
  className,
}: {
  ecosystem: string;
  className?: string;
}) {
  const icon = ECOSYSTEM_ICONS[ecosystem];
  if (!icon) return null;
  return (
    <svg
      role="img"
      viewBox="0 0 24 24"
      fill="currentColor"
      className={cn("size-3.5 shrink-0", className)}
      aria-hidden="true"
    >
      <path d={icon.path} />
    </svg>
  );
}

// EcosystemBadge is the pillbox every screen already renders for an
// artifact/upstream/credential's ecosystem (<Badge>{ecosystem}</Badge>)
// — same component, same props, with the real brand mark placed before
// the label text instead of the label standing alone. Drop-in
// replacement: every existing call site is exactly `<Badge>{expr}</Badge>`
// with no other props, so this takes the same ecosystem value and
// forwards everything else Badge accepts.
export function EcosystemBadge({
  ecosystem,
  className,
  ...props
}: { ecosystem: string } & Omit<BadgeProps, "children">) {
  return (
    <Badge className={cn("gap-1.5", className)} {...props}>
      <EcosystemIcon ecosystem={ecosystem} />
      {ecosystem}
    </Badge>
  );
}
