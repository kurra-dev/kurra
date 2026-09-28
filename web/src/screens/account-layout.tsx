import { Outlet } from "@tanstack/react-router";

import { useAuth } from "@/lib/auth";
import { PageHeader } from "@/components/page-header";
import { PageTabs } from "@/components/page-tabs";
import { Card } from "@/components/ui/card";
import { Badge } from "@/components/ui/badge";
import { Avatar, AvatarImage, AvatarFallback } from "@/components/ui/avatar";

// AccountLayout is the /account group — General/Activity, previously a
// client-side tab toggle on one screen. Matches Account.dc.html —
// reached only from the avatar (app-shell.tsx), never the sidebar:
// it's the caller's own identity/tokens/sessions/activity, available
// at every role with no permission gate at all (see
// internal/api/me_self_service.go's doc — deliberately un-tenant-
// scoped in the URL and not admin-gated). See RegistryLayout/
// AccessLayout for the general shape this now follows: PageTabs with
// real routes, not governance.tsx's client-state filter-toggle style
// — General/Activity are separate sections of one settings page, not
// a filter over one dataset.
export function AccountLayout() {
  const { me } = useAuth();
  const initials = (me.name || me.login || me.tenant.name)
    .slice(0, 2)
    .toUpperCase();

  return (
    <div>
      <PageHeader
        title="Your Account"
        subtitle="Manage your access tokens, authenticated sessions, and recent activity below."
      />
      <Card className="mb-6">
        <div className="flex items-center gap-4">
          <Avatar className="h-12 w-12 text-base">
            {me.avatar_url && <AvatarImage src={me.avatar_url} alt="" />}
            <AvatarFallback>{initials}</AvatarFallback>
          </Avatar>
          <div>
            <div className="flex items-center gap-2 text-sm font-semibold">
              {me.name || me.login || "You"}
              <Badge variant="outline">{me.role}</Badge>
            </div>
            <div className="text-xs text-text-muted">id: {me.user_id}</div>
          </div>
        </div>
      </Card>

      <PageTabs
        tabs={[
          { to: "/account/general", label: "General" },
          { to: "/account/activity", label: "Activity" },
        ]}
      />
      <Outlet />
    </div>
  );
}
