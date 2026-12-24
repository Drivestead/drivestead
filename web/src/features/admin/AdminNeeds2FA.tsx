import { ShieldCheck } from "lucide-react";
import { Link } from "react-router";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardHeader, CardTitle } from "@/components/ui/card";
import { PageHeader } from "@/components/ui/misc";

/** Shown instead of the admin pages while the session rests on a password alone. */
export function AdminNeeds2FA() {
  return (
    <>
      <PageHeader title="Administration" />
      <Card>
        <CardHeader>
          <CardTitle className="flex items-center gap-2"><ShieldCheck className="size-5" /> Turn on two-factor sign-in first</CardTitle>
        </CardHeader>
        <CardContent className="grid gap-3 text-sm">
          <p>An admin can see and change everything here, so a password alone isn't enough to open these pages.</p>
          <p className="text-muted-foreground">Set up two-factor sign-in and this page opens straight away. If you already have a passkey, sign out and sign in with it instead.</p>
          <Button asChild className="justify-self-start"><Link to="/settings?tab=security">Set up two-factor sign-in</Link></Button>
        </CardContent>
      </Card>
    </>
  );
}
