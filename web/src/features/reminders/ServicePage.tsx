import { loadError } from "@/lib/loadError";
import * as React from "react";
import { CalendarClock, Plus } from "lucide-react";
import { useReminders, useVehicles } from "@/lib/queries";
import { LogService } from "@/features/service/LogService";
import { Button } from "@/components/ui/button";
import { Dialog } from "@/components/ui/dialog";
import { Checkbox } from "@/components/ui/input";
import { ErrorBox, Loading, PageHeader, Tabs } from "@/components/ui/misc";
import { ReminderList } from "@/features/vehicles/VehicleDetailPage";
import { useSearchParams } from "react-router";
import { WarrantiesPanel } from "@/features/warranties/Warranties";
import { useShown } from "@/lib/features";
import { useInSight } from "@/features/vehicles/archived";
import { HiddenNote } from "@/components/HiddenNote";
import { ReminderForm } from "./ReminderForm";

type Tab = "scheduled" | "warranties";

/** All scheduled services and warranties across vehicles. */
export function ServicePage() {
  const [params, setParams] = useSearchParams();
  const tab: Tab = params.get("tab") === "warranties" ? "warranties" : "scheduled";
  // Hidden, but opened by a link such as a notification's: the tab is there until you leave it.
  const withWarranties = useShown()("warranties") || tab === "warranties";
  const reminders = useReminders();
  const inSight = useInSight();
  const [adding, setAdding] = React.useState(false);
  const [logging, setLogging] = React.useState(false);
  // Neither button leads anywhere without a vehicle the caller may use it on.
  const current = (useVehicles().data ?? []).filter((v) => !v.archived);
  const loggable = current.filter((v) => v.access !== "view");
  const canSchedule = current.some((v) => v.access === "owner");
  const [showDone, setShowDone] = React.useState(false);
  const list = (reminders.data ?? []).filter((r) => (showDone || !r.completed) && inSight(r));
  return (
    <>
      <PageHeader
        title="Service"
        actions={tab === "scheduled" && loggable.length > 0 && <>
          <Button onClick={() => setLogging(true)}><Plus /> Log service</Button>
          {canSchedule && (
            <Button variant="outline" aria-label="Schedule service" onClick={() => setAdding(true)}>
              <CalendarClock /> <span>Schedule<span className="max-sm:hidden"> service</span></span>
            </Button>
          )}
        </>}
        tabs={withWarranties &&
          <Tabs<Tab>
            value={tab}
            onChange={(t) => setParams(t === "scheduled" ? {} : { tab: t }, { replace: true })}
            tabs={[{ value: "scheduled", label: "Scheduled" }, { value: "warranties", label: "Warranties" }]}
          />
        }
      />
      {tab === "warranties" ? (
        <>
          <HiddenNote feature="warranties" />
          <p className="mb-4 text-sm text-muted-foreground">What's still covered, on every vehicle. Choose how you're told under Settings, Preferences.</p>
          <WarrantiesPanel />
        </>
      ) : (
        <>
          <p className="mb-2 max-w-3xl text-sm text-muted-foreground">
            Due by mileage, date, or whichever comes first. Mileage due dates are estimated from your recent driving. Email alerts follow your thresholds in Settings.
          </p>
          <Checkbox className="mb-3 min-h-11" label="Show completed" checked={showDone} onChange={(e) => setShowDone(e.target.checked)} />
          {reminders.isLoading ? <Loading /> : loadError(reminders) ? <ErrorBox error={loadError(reminders)} /> : <ReminderList reminders={list} showVehicle />}
        </>
      )}
      <Dialog open={logging} onClose={() => setLogging(false)} title="Log service" wide>
        {logging && <LogService vehicles={loggable} onSaved={() => setLogging(false)} />}
      </Dialog>
      <Dialog open={adding} onClose={() => setAdding(false)} title="Schedule service">
        {adding && <ReminderForm onSaved={() => setAdding(false)} />}
      </Dialog>
    </>
  );
}
