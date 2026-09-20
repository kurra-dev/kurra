import { useState, type ReactNode } from "react";
import { TriangleAlert } from "lucide-react";

import {
  AlertDialog,
  AlertDialogTrigger,
  AlertDialogContent,
  AlertDialogHeader,
  AlertDialogFooter,
  AlertDialogTitle,
  AlertDialogDescription,
  AlertDialogAction,
  AlertDialogCancel,
} from "@/components/ui/alert-dialog";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";

// A stronger destructive confirmation than ConfirmDeleteDialog — for the
// handful of truly catastrophic, blast-radius-spanning deletes (an
// organization, a tenant) where naming the target in a description isn't
// enough friction. Requires typing the target's exact name to enable the
// destructive action, and shows a real impact list rather than a single
// sentence. See DeleteOrgConfirm.dc.html / DeleteTenantConfirm.dc.html.
export function TypeToConfirmDialog({
  trigger,
  title,
  description,
  impact,
  confirmWord,
  confirmLabel,
  onConfirm,
  pending,
}: {
  trigger: ReactNode;
  title: string;
  description: ReactNode;
  impact: { icon: ReactNode; text: ReactNode }[];
  confirmWord: string;
  confirmLabel: string;
  onConfirm: () => void;
  pending?: boolean;
}) {
  const [typed, setTyped] = useState("");
  const matches = typed.length > 0 && typed === confirmWord;

  return (
    <AlertDialog onOpenChange={(open) => !open && setTyped("")}>
      <AlertDialogTrigger asChild>{trigger}</AlertDialogTrigger>
      <AlertDialogContent>
        <div className="mb-3 flex h-9 w-9 items-center justify-center rounded-[var(--radius)] bg-danger/15 text-danger">
          <TriangleAlert className="h-5 w-5" aria-hidden="true" />
        </div>
        <AlertDialogHeader>
          <AlertDialogTitle>{title}</AlertDialogTitle>
          <AlertDialogDescription>{description}</AlertDialogDescription>
        </AlertDialogHeader>

        <ul className="mb-4 divide-y divide-border rounded-[var(--radius)] border border-border bg-surface-alt text-xs text-text-muted">
          {impact.map((item, i) => (
            <li key={i} className="flex items-center gap-2 px-3 py-2">
              <span className="shrink-0 text-text-faint" aria-hidden="true">
                {item.icon}
              </span>
              <span>{item.text}</span>
            </li>
          ))}
        </ul>

        <div className="mb-1 space-y-1.5">
          <Label htmlFor="type-to-confirm-input">
            Type{" "}
            <span className="font-mono font-semibold text-text">
              {confirmWord}
            </span>{" "}
            to confirm
          </Label>
          <Input
            id="type-to-confirm-input"
            value={typed}
            onChange={(e) => setTyped(e.target.value)}
            placeholder={confirmWord}
            autoComplete="off"
          />
        </div>

        <AlertDialogFooter>
          <AlertDialogCancel>Cancel</AlertDialogCancel>
          <AlertDialogAction
            disabled={!matches || pending}
            onClick={onConfirm}
          >
            {pending ? "Working…" : confirmLabel}
          </AlertDialogAction>
        </AlertDialogFooter>
      </AlertDialogContent>
    </AlertDialog>
  );
}
