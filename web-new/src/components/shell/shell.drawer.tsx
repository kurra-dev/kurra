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
  drawerWidth,
} from "./shell.variants";

/** Logo, close, Search, the sections and the footer: the content of the drawer (also drawn static in the states). */
export function ShellDrawerBody() {
  // eslint-disable-next-line lingui/no-unlocalized-strings -- developer-facing part name in an error
  const ctx = useShellInternal("Drawer");
  const { messages } = ctx;
  return (
    <>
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
    </>
  );
}

/** The phone menu: the real `drawer` from the left, `--menu-drawer-w` wide, canvas fill (SHL-12). */
export function ShellDrawer() {
  return (
    <DrawerContent
      scoped={false}
      data-shell-part="drawer"
      className={drawerPanelClass}
      style={drawerWidth}
    >
      <ShellDrawerBody />
    </DrawerContent>
  );
}
