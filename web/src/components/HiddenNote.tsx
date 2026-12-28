import { Link } from "react-router";
import { useUser } from "@/features/auth/auth";
import { FEATURES, useShown, type Feature } from "@/lib/features";
import { Notice } from "@/components/ui/misc";

/** On a hidden page reached by a link, such as a bookmark or a notification: why the menus don't list it. */
export function HiddenNote({ feature }: { feature: Feature }) {
  const shown = useShown();
  const admin = useUser().role === "admin";
  if (shown(feature)) return null;
  const label = FEATURES.find((f) => f.name === feature)!.label;
  return (
    <Notice className="mb-4">
      {label} is hidden from the menus, but everything here still works.{" "}
      {admin ? <Link to="/admin?tab=features" className="underline underline-offset-4">Show it again</Link> : "An administrator can show it again."}
    </Notice>
  );
}
