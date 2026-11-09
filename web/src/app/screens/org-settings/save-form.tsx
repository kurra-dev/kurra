import { useEffect, useRef, type FormEvent, type ReactNode } from "react";

import { Button } from "@/components/button";
import {
  FormLayout,
  FormLayoutFooter,
  FormLayoutStatus,
  useFormGuard,
} from "@/components/form-layout";
import { Icon } from "@/components/icon";
import { InlineAlert } from "@/components/inline-alert";
import { Panel, PanelBody } from "@/components/panel";
import { SettingsRowGroup } from "@/components/settings-row";

import { useOrgSettingsMessages } from "./org-settings.messages";
import type { NavigationBlockerState } from "./section-access";

export interface SaveFormProps {
  /** Accessible name of the form. */
  label: string;
  dirty: boolean;
  saving: boolean;
  /** The last save failure, shown above the buttons while there are still unsaved changes. */
  error?: ReactNode;
  onSave: () => Promise<void> | void;
  /** Throws away the changes. */
  onDiscard: () => void;
  navigationBlocker?: NavigationBlockerState | undefined;
  /** The rows: `SettingsRow`s with `apply="save"`. */
  children: ReactNode;
}

/**
 * A panel of settings that save together (SET-04): rows with `apply="save"`, and a footer with Save and Discard that
 * appears once something changed. Leaving the page with unsaved changes asks first, through the router's blocker
 * (the page keeps one for all sections). A section that needs a drawer or a dialog for adding things does not use this.
 */
export function SaveForm({
  label,
  dirty,
  saving,
  error,
  onSave,
  onDiscard,
  navigationBlocker,
  children,
}: SaveFormProps) {
  const t = useOrgSettingsMessages();
  const proceeded = useRef(false);
  return (
    <Panel variant="flush" aria-label={label} data-slot="org-settings-form">
      <PanelBody>
        <FormLayout
          scoped={false}
          guard="inline"
          className="max-w-none [&_[data-slot=settings-row-description]]:max-w-none"
          dirty={dirty}
          submitting={saving}
          onSubmit={(event: FormEvent<HTMLFormElement>) => {
            event.preventDefault();
            return onSave();
          }}
          onCancel={() => {
            proceeded.current = true;
            onDiscard();
            navigationBlocker?.proceed?.();
          }}
        >
          <GuardBridge
            dirty={dirty}
            blocker={navigationBlocker}
            proceeded={proceeded}
          />
          <SettingsRowGroup apply="save">{children}</SettingsRowGroup>
          {error && dirty ? (
            <InlineAlert tone="error" insertion="dynamic">
              {error}
            </InlineAlert>
          ) : null}
          {dirty ? (
            <FormLayoutFooter>
              <FormLayoutStatus>
                <Icon name="edit" size={16} />
                {t.unsavedChanges}
              </FormLayoutStatus>
              <Button onClick={onDiscard}>{t.discard}</Button>
              <Button type="submit" variant="primary" loading={saving}>
                {t.save}
              </Button>
            </FormLayoutFooter>
          ) : null}
        </FormLayout>
      </PanelBody>
    </Panel>
  );
}

/** Opens the inline guard when the router blocks a navigation while the form is dirty; a clean form lets it through. */
function GuardBridge({
  dirty,
  blocker,
  proceeded,
}: {
  dirty: boolean;
  blocker: NavigationBlockerState | undefined;
  proceeded: { current: boolean };
}) {
  const guard = useFormGuard();
  const opened = useRef(false);
  const wasGuarding = useRef(false);
  const blocked = blocker?.state === "blocked";
  useEffect(() => {
    if (!blocked) {
      opened.current = false;
      return;
    }
    if (opened.current || !dirty) return;
    opened.current = true;
    proceeded.current = false;
    guard.requestCancel();
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [blocked]);
  useEffect(() => {
    if (wasGuarding.current && !guard.guarding && !proceeded.current)
      blocker?.reset?.();
    wasGuarding.current = guard.guarding;
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [guard.guarding]);
  return null;
}
