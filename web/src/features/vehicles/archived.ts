import { useUser } from "@/features/auth/auth";
import { useVehicles } from "@/lib/queries";

/** For lists across vehicles: leaves out what belongs to an archived one, for users who hide those. */
export function useInSight(): (x: { vehicle_id: number }) => boolean {
  const hide = useUser().hide_archived;
  const vehicles = useVehicles();
  if (!hide) return () => true;
  const archived = new Set(vehicles.data?.filter((v) => v.archived).map((v) => v.id));
  return (x) => !archived.has(x.vehicle_id);
}
