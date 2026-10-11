import { cva } from "class-variance-authority";

// Box and control classes. States read the control's attributes through has-[] (CC-18); no variant axes (TXT section 4).
export const textInputVariants = cva([
  "flex w-full min-w-field max-w-form items-stretch min-h-control rounded-control border border-border-strong bg-bg-surface text-fg-default text-body",
  "in-data-[density=compact]:max-w-field-compact @max-cq-sm/vp:in-data-[density=compact]:max-w-none",
  "surface-subtle:border-border-strong-subtle surface-inset:border-border-strong-subtle",
  "transition-colors duration-fast ease-std",
  "has-[input:read-write]:hover:border-fg-muted",
  "has-[input:focus-visible]:border-brand focus-ring-within has-[input:focus-visible]:outline-offset-1!",
  "has-[input[readonly]]:border-border-default has-[input[readonly]]:bg-bg-subtle",
  "has-[input:disabled]:cursor-not-allowed has-[input:disabled]:border-dashed has-[input:disabled]:border-border-disabled has-[input:disabled]:bg-bg-disabled has-[input:disabled]:text-fg-disabled",
  "has-[input[aria-invalid=true]]:border-verdict-block",
]);

export const textInputControlClass =
  "min-w-0 flex-1 border-0 bg-transparent text-inherit px-pad py-0 outline-none text-input placeholder:text-fg-subtle read-only:cursor-default disabled:cursor-not-allowed";
