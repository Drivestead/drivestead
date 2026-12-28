import { Car } from "lucide-react";
import { apiUrl } from "@/lib/api";
import { cn } from "@/lib/utils";
import type { Vehicle } from "@/lib/types";

/** A vehicle's cover photo, or a car on gray without one. */
export function Thumb({ v, className, iconClassName }: { v?: Vehicle; className?: string; iconClassName?: string }) {
  return (
    <div className={cn("flex items-center justify-center overflow-hidden bg-muted", className)}>
      {v?.cover_attachment_id ? (
        <img src={apiUrl(`api/attachments/${v.cover_attachment_id}/thumb`)} alt="" className="size-full object-cover" loading="lazy" />
      ) : (
        <Car className={cn("text-muted-foreground", iconClassName)} aria-hidden="true" />
      )}
    </div>
  );
}
