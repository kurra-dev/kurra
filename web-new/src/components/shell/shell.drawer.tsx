import { DrawerClose, DrawerContent, DrawerTitle } from "@/components/drawer";
import { Icon } from "@/components/icon";
import { IconButton } from "@/components/icon-button";

import { useShellInternal } from "./shell.context";
import { moveFocus } from "./shell.roving";
import { ShellFooter, ShellNavBody } from "./shell.nav";
import {
  drawerCloseClass,
  drawerHeaderClass,
  drawerPanelClass,
  drawerScrollClass,
} from "./shell.variants";

/** The phone menu: the real `drawer` from the left, `--menu-drawer-w` wide, canvas fill (SHL-12). */
export function ShellDrawer() {
  const ctx = useShellInternal("Drawer");
  const { messages } = ctx;
  return (
    <DrawerContent
      scoped={false}
      data-shell-part="drawer"
      className={drawerPanelClass}
      style={{ width: "min(var(--menu-drawer-w), calc(100% - 40px))" }}
    >
      <DrawerTitle className="sr-only">{messages.drawerTitle}</DrawerTitle>
      <nav
        aria-label={messages.primaryNavLabel}
        data-slot="shell-drawer"
        className={drawerScrollClass}
        onKeyDown={(e) =>
          moveFocus(e, e.currentTarget, "a[href],button:not([disabled])")
        }
      >
        <div className={drawerHeaderClass}>
          <span className="flex shrink-0">{ctx.logo}</span>
          <DrawerClose asChild>
            <IconButton
              aria-label={messages.closeMenuLabel}
              className={drawerCloseClass}
            >
              <Icon name="close" size={20} />
            </IconButton>
          </DrawerClose>
        </div>
        <ShellNavBody />
        <ShellFooter collapsible={false} />
      </nav>
    </DrawerContent>
  );
}
