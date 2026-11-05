/** Tells a package published to a hosted registry from the mirrors' package of the same name. */
export function HostedMark({ label }: { label: string }) {
  return (
    <span
      data-slot="hosted-mark"
      className="shrink-0 font-sans text-small text-fg-muted"
    >
      {label}
    </span>
  );
}
