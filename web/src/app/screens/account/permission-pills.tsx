import { Badge } from "@/components/badge";

/** Permission keys as one mono pill each, wrapping. The list is named by `label`; the pills aren't copy controls. */
export function PermissionPills({
  keys,
  label,
}: {
  keys: readonly string[];
  label: string;
}) {
  return (
    <ul
      aria-label={label}
      data-slot="permission-pills"
      className="m-0 flex list-none flex-wrap gap-1.5 p-0"
    >
      {keys.map((k) => (
        <li key={k} className="flex">
          <Badge className="text-mono">{k}</Badge>
        </li>
      ))}
    </ul>
  );
}
