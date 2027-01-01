import { ShieldCheck } from "lucide-react";
import { Link } from "react-router";
import { Button } from "@/components/ui/button";
import { TitledBox } from "@/components/ui/titled-box";
import { PageHeader } from "@/components/ui/misc";

/** Shown instead of the admin pages while the session rests on a password alone. */
export function AdminNeeds2FA() {
  return (
    <>
      <PageHeader title="Administration" />
      <TitledBox title="Turn on two-factor sign-in first" icon={ShieldCheck}>
        <div className="grid gap-3 text-sm">
          <p>An admin can see and change everything here, so a password alone isn't enough to open these pages.</p>
          <p className="text-muted-foreground">Set up two-factor sign-in and this page opens straight away. If you already have a passkey, sign out and sign in with it instead.</p>
          <Button asChild className="justify-self-start"><Link to="/settings?tab=security">Set up two-factor sign-in</Link></Button>
        </div>
      </TitledBox>
    </>
  );
}
