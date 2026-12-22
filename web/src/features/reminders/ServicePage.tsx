import * as React from "react";
import { Plus } from "lucide-react";
import { useReminders } from "@/lib/queries";
import { Button } from "@/components/ui/button";
import { Dialog } from "@/components/ui/dialog";
import { Checkbox } from "@/components/ui/input";
import { ErrorBox, Loading, PageHeader } from "@/components/ui/misc";
import { ReminderList } from "@/features/vehicles/VehicleDetailPage";
import { ReminderForm } from "./ReminderForm";

/** All scheduled services across vehicles, most urgent first. */
export function ServicePage() {
  const reminders = useReminders();
  const [adding, setAdding] = React.useState(false);
  const [showDone, setShowDone] = React.useState(false);
  const list = (reminders.data ?? []).filter((r) => showDone || !r.completed);

  return (
    <>
      <PageHeader
        title="Scheduled service"
        description="Due by mileage, date, or whichever comes first. Mileage due dates are estimated from your recent driving. Email alerts follow your thresholds in Settings."
        actions={<Button onClick={() => setAdding(true)}><Plus /> Schedule service</Button>}
      />
      <Checkbox className="mb-3" label="Show completed" checked={showDone} onChange={(e) => setShowDone(e.target.checked)} />
      {reminders.isLoading ? <Loading /> : reminders.error ? <ErrorBox error={reminders.error} /> : <ReminderList reminders={list} showVehicle />}
      <Dialog open={adding} onClose={() => setAdding(false)} title="Schedule service">
        {adding && <ReminderForm onSaved={() => setAdding(false)} />}
      </Dialog>
    </>
  );
}
