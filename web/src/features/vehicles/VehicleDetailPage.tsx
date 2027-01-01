import { scheduleFacts } from "@/features/reminders/scheduleFacts";
import { loadError } from "@/lib/loadError";
import { PageTitle } from "@/components/ui/page-title";
import * as React from "react";
import { Link, useNavigate, useParams, useSearchParams } from "react-router";
import { useQueryClient } from "@tanstack/react-query";
import { AlertTriangle, ArrowDown, ArrowUp, ArrowUpDown, CalendarClock, CheckCircle2, ChevronLeft, ClipboardList, Eye, Fuel, Pencil, Plus, Receipt, Trash2, Users, Wallet, Wrench, Zap, ChevronDown } from "lucide-react";
import { useMediaQuery } from "@/lib/useMediaQuery";
import { apiUrl, del, post } from "@/lib/api";
import { dataKeys, useExpenses, useFuel, useReminders, useService, useServiceTypes, useUpgrades, useVehicle, useVehicles } from "@/lib/queries";
import {
  civilDate, dateTime, distanceLabel, distanceWord, economyLabel, money, moneyAmount, num, todayISO, vehicleTitle, volumeLabel, last12From } from "@/lib/format";
import { parseNumber, UNREADABLE_WHOLE } from "@/lib/numbers";
import type { Expense, ExpenseRecurrence, FuelLog, LoggedBy, Part, Reminder, ServiceRecord, Upgrade, Vehicle } from "@/lib/types";
import { loadFuelSort, nextSort, saveFuelSort, sortFuel, withTrip, type FuelSort, type FuelSortKey } from "@/lib/fuelSort";
import { useUser } from "@/features/auth/auth";
import { EstimateNote, StatusBadge, dueText } from "@/features/reminders/status";
import { FuelForm } from "@/features/fuel/FillUpPage";
import { ServiceForm } from "@/features/service/ServiceForm";
import { Chip } from "@/components/ui/chip";
import { EntryViews } from "./EntryViews";
import { UpgradeForm } from "@/features/upgrades/UpgradeForm";
import { useViewMode, ViewToggle, type ViewMode } from "@/components/ui/view-toggle";
import { EconomyStrip, PhoneFuelLog } from "./FuelLogViews";
import { DropNotice } from "./DropNotice";
import { ReminderForm } from "@/features/reminders/ReminderForm";
import { DueFacts } from "@/features/reminders/DueFacts";
import { ReminderCard } from "@/features/reminders/ReminderCard";
import { ReminderRows } from "@/features/reminders/ReminderRows";
import { byUrgency, groupByVehicle, nextService } from "@/features/reminders/schedule";
import { ExpenseForm, RecurrenceForm, intervalLabel } from "@/features/expenses/ExpenseForm";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardHeader, CardTitle } from "@/components/ui/card";
import { BOX, Facts, TitledBox } from "@/components/ui/titled-box";
import { Split } from "@/components/SpendSplit";
import { Dialog, useConfirm } from "@/components/ui/dialog";
import { Input } from "@/components/ui/input";
import { Badge, Band, EmptyState, ErrorBox, Field, Loading, Notice, Tabs } from "@/components/ui/misc";
import { Attachments } from "./Attachments";
import { useRecordWarranties, WarrantiesPanel } from "@/features/warranties/Warranties";
import { DocumentsTab } from "@/features/documents/DocumentsTab";
import { VehicleForm } from "./VehicleForm";
import { HistoryButton } from "./HistoryDialog";
import { FEATURES, useShown } from "@/lib/features";
import { HiddenNote } from "@/components/HiddenNote";
import { VehicleBox } from "@/features/reminders/VehicleBox";
import { IssuesBox, IssuesTab } from "@/features/issues/Issues";
import { TimelineLink } from "@/features/timeline/Timeline";
import { cn } from "@/lib/utils";
import { TiresBox, TiresTab } from "@/features/tires/TiresTab";
import { BackLink } from "@/components/ui/back-link";

type Tab = "overview" | "fuel" | "service" | "upgrades" | "expenses" | "schedule" | "issues" | "tires" | "warranties" | "documents" | "photos";
const TABS: { value: Tab; label: string }[] = [
  { value: "overview", label: "Overview" },
  { value: "fuel", label: "Fuel" },
  { value: "service", label: "Service" },
  { value: "upgrades", label: "Upgrades" },
  { value: "expenses", label: "Expenses" },
  { value: "schedule", label: "Schedule" },
  { value: "issues", label: "Issues" },
  { value: "tires", label: "Tires" },
  { value: "warranties", label: "Warranties" },
  { value: "documents", label: "Documents" },
  { value: "photos", label: "Photos" },
];

const canLog = (v: Vehicle) => v.access === "owner" || v.access === "log";

/** "Logged by …" for entries someone else entered. */
function LoggedByNote({ r }: { r: LoggedBy }) {
  const user = useUser();
  if (!r.logged_by || r.created_by === user.id) return null;
  return <span className="text-xs text-muted-foreground">Logged by {r.logged_by}</span>;
}

/** Badge shown on vehicles shared with the caller. */
export function SharedBadge({ v }: { v: Pick<Vehicle, "access" | "owner_username"> }) {
  if (v.access === "owner") return null;
  return (
    <Badge variant="secondary" className="gap-1" title={v.access === "log" ? "You can log fill-ups, service and shared expenses" : "View only"}>
      {v.access === "log" ? <Users className="size-3" /> : <Eye className="size-3" />}
      {v.owner_username ? `Shared by ${v.owner_username}, ` : "Shared, "}
      {v.access === "log" ? "Can log" : "View only"}
    </Badge>
  );
}

function useRefresh() {
  const qc = useQueryClient();
  return React.useCallback(() => dataKeys.forEach((k) => qc.invalidateQueries({ queryKey: [k] })), [qc]);
}

/** Delete with confirmation; reports errors through a callback. */
function useDelete(onError: (e: unknown) => void) {
  const confirm = useConfirm();
  const refresh = useRefresh();
  return async (path: string, what: string, note = "") => {
    if (!confirm(`Delete this ${what}? This cannot be undone.${note}`)) return false;
    try {
      await del(path);
      refresh();
      return true;
    } catch (e) {
      onError(e);
      return false;
    }
  };
}

export function VehicleDetailPage() {
  const id = Number(useParams().id);
  const vehicle = useVehicle(id);
  const next = nextService(useReminders(id).data ?? []);
  const [params, setParams] = useSearchParams();
  const tab = (TABS.some((t) => t.value === params.get("tab")) ? params.get("tab") : "overview") as Tab;
  const shown = useShown();
  const feature = FEATURES.find((f) => f.name === tab);
  const [saved, setSaved] = React.useState(params.get("saved") === "1");
  const [receiptFailed, setReceiptFailed] = React.useState(params.get("receipt") === "failed");
  const [editing, setEditing] = React.useState(false);
  const [err, setErr] = React.useState<unknown>(null);
  const navigate = useNavigate();
  const confirm = useConfirm();
  const refresh = useRefresh();

  React.useEffect(() => {
    if (params.get("saved") === "1") {
      const next = new URLSearchParams(params);
      next.delete("saved");
      next.delete("receipt");
      setParams(next, { replace: true });
      const t = window.setTimeout(() => setSaved(false), 4000);
      return () => window.clearTimeout(t);
    }
  }, [params, setParams]);

  if (!Number.isFinite(id)) return <ErrorBox error={new Error("Unknown vehicle")} />;
  if (vehicle.isLoading) return <Loading />;
  if (loadError(vehicle) || !vehicle.data) return <ErrorBox error={loadError(vehicle) ?? new Error("Not found")} />;
  const v = vehicle.data;

  // On a phone only the overview has the whole header: elsewhere it is one line,
  // so the records the tab is for start higher up.
  const compact = tab !== "overview";
  const onlyFull = compact ? "max-md:hidden" : "";

  const setTab = (t: Tab) => setParams(t === "overview" ? {} : { tab: t }, { replace: true });
  const remove = async () => {
    if (!confirm(`Delete ${vehicleTitle(v)} and ALL of its fuel, service, upgrade, expense, reminder, issue, tire, warranty, document and photo records? This cannot be undone.`)) return;
    try {
      await del(`api/vehicles/${v.id}`);
      refresh();
      navigate("/vehicles");
    } catch (e) {
      setErr(e);
    }
  };

  return (
    <>
      <Band>
        <div className={cn("max-md:-mb-2", onlyFull)}><BackLink to="/vehicles">Vehicles</BackLink></div>
        <div className={cn("grid gap-4 pb-2 md:grid-cols-[minmax(0,1fr)_20rem] md:items-end md:gap-10 md:pb-6", compact && "max-md:pb-0")}>
          {/* The buttons sit beside the name, and wrap under it only when the text is enlarged. */}
          <div className={cn("flex flex-wrap items-center gap-3 md:gap-x-10", compact && "max-md:min-h-13 max-md:gap-x-1")}>
            {compact && (
              <Link to="/vehicles" aria-label="Vehicles" className="-ml-3 grid size-11 shrink-0 place-items-center rounded-md text-muted-foreground hover:text-foreground focus-visible:outline-2 focus-visible:outline-ring md:hidden">
                <ChevronLeft className="size-5" aria-hidden />
              </Link>
            )}
            <div className="min-w-0 flex-[1_1_8.5rem] md:flex-[0_1_auto]">
              <PageTitle className={cn("text-[1.625rem] font-semibold leading-[1.1] wrap-anywhere md:text-5xl", compact && "max-md:text-xl")} detail={TABS.find((x) => x.value === tab)?.label}>{`${v.make} ${v.model}`.trim() || vehicleTitle(v)}</PageTitle>
              <p className={cn("mt-1 text-muted-foreground tabular-nums md:text-lg", onlyFull)}>
                {[
                  [v.year, v.trim].filter(Boolean).join(" "),
                  v.current_odometer ? `${num(v.current_odometer)} ${distanceLabel(v.odometer_unit)}` : "No odometer readings yet",
                  v.plate,
                ].filter(Boolean).join(", ")}
              </p>
              {(v.archived || v.access !== "owner") && (
                <p className={cn("mt-1 flex flex-wrap gap-2", onlyFull)}>
                  {v.archived && <Badge variant="secondary">Archived</Badge>}
                  <SharedBadge v={v} />
                </p>
              )}
            </div>
            {compact && next && <div className="shrink-0 md:hidden"><StatusBadge status={next.status} estimated={next.status_estimated} /></div>}
            <div className={cn("flex shrink-0 gap-2", onlyFull)}>
              {canLog(v) && (
                <Button asChild className="min-h-11 max-md:px-3">
                  <Link to={`/fuel/new?vehicle=${v.id}`} aria-label="Add fill-up">
                    <span className="max-[374px]:hidden">Add fill-up</span>
                    <span className="min-[375px]:hidden">Fill-up</span>
                  </Link>
                </Button>
              )}
              {v.access === "owner" && (
                <Button variant="outline" aria-label="Edit vehicle" title="Edit vehicle" className="min-h-11 max-md:w-11 max-md:px-0" onClick={() => setEditing(true)}>
                  <Pencil className="md:hidden" /><span className="max-md:hidden">Edit</span>
                </Button>
              )}
            </div>
          </div>
          {next && (
            <div className={onlyFull}>
              <div className="flex items-baseline justify-between gap-4">
                <span className="min-w-0 font-semibold wrap-anywhere">{next.title}</span>
                <StatusBadge status={next.status} estimated={next.status_estimated} />
              </div>
              <DueFacts r={next} />
            </div>
          )}
        </div>
        {/* A hidden tab opened by a link is there until you leave it. */}
        <Tabs tabs={TABS.filter((t) => shown(t.value) || t.value === tab)} value={tab} onChange={setTab} />
      </Band>
      {saved && <Notice className="mb-4 border-success/40 bg-success/10"><CheckCircle2 className="mr-2 inline size-4 text-success" />Saved.</Notice>}
      {receiptFailed && (
        <Notice className="mb-4 border-warning/60 bg-warning/10">
          <AlertTriangle className="mr-2 inline size-4 text-warning" />
          The fill-up was saved, but the receipt didn't upload. Tap the fill-up's edit button to add it again.
          <button type="button" className="ml-2 underline" onClick={() => setReceiptFailed(false)}>Dismiss</button>
        </Notice>
      )}
      <ErrorBox error={err} />
      {feature && <HiddenNote feature={feature.name} />}
      {/* The open tab is the heading the records below belong to. */}
      {tab !== "overview" && <h2 className="sr-only">{TABS.find((t) => t.value === tab)?.label}</h2>}
      {tab === "overview" && <Overview v={v} onTab={setTab} />}
      {tab === "fuel" && <FuelTab v={v} />}
      {tab === "service" && <ServiceTab v={v} />}
      {tab === "upgrades" && <UpgradesTab v={v} />}
      {tab === "expenses" && <ExpensesTab v={v} />}
      {tab === "schedule" && <ScheduleTab v={v} />}
      {tab === "issues" && <IssuesTab v={v} />}
      {tab === "tires" && <TiresTab v={v} />}
      {tab === "warranties" && <WarrantiesPanel v={v} />}
      {tab === "documents" && <DocumentsTab v={v} />}
      {tab === "photos" && <Attachments vehicleId={v.id} kind="photo" allowCover={v.access === "owner"} canUpload={v.access === "owner"} />}

      <Dialog open={editing && v.access === "owner"} onClose={() => setEditing(false)} title="Edit vehicle" wide>
        <VehicleForm vehicle={v} onSaved={() => { setEditing(false); refresh(); }} />
        <div className="mt-6 border-t pt-4">
          <Button variant="destructive" onClick={remove}><Trash2 /> Delete vehicle</Button>
        </div>
      </Dialog>
    </>
  );
}

function Overview({ v, onTab }: { v: Vehicle; onTab: (t: Tab) => void }) {
  const user = useUser();
  const fuel = useFuel(v.id);
  const reminders = useReminders(v.id);
  const service = useService(v.id);
  const upgrades = useUpgrades(v.id);
  const expenses = useExpenses(v.id);
  const shown = useShown();
  const s = fuel.data?.summary;
  const econ = economyLabel(fuel.data?.economy_unit ?? user.economy_unit);
  const open = (reminders.data ?? []).filter((r) => !r.completed);
  const totalService = (service.data ?? []).reduce((a, r) => a + r.cost_cents, 0);
  const totalFuel = (fuel.data?.logs ?? []).reduce((a, l) => a + l.total_cost_cents, 0);
  // Planned upgrades aren't money spent yet; removed ones were. Same rule as the dashboard.
  const totalUpgrades = (upgrades.data?.upgrades ?? []).reduce((a, u) => a + (u.status === "planned" ? 0 : u.cost_cents ?? 0), 0);
  const totalOther = (expenses.data?.expenses ?? []).reduce((a, x) => a + x.amount_cents, 0);
  // No total until every part has loaded, so it is never short.
  const allSpent = fuel.data && service.data && upgrades.data && expenses.data
    ? totalFuel + totalService + totalUpgrades + totalOther
    : null;

  // A hidden kind with money in it stays, so the amounts still add up to the total.
  const parts = [
    { name: "Fuel", cents: totalFuel, color: "var(--chart-1)" },
    { name: "Service", cents: totalService, color: "var(--chart-2)" },
    ...(shown("upgrades") || totalUpgrades > 0 ? [{ name: "Upgrades", cents: totalUpgrades, color: "var(--chart-3)" }] : []),
    ...(shown("expenses") || totalOther > 0 ? [{ name: "Other expenses", cents: totalOther, color: "var(--chart-4)" }] : []),
  ];
  const sharedWith = v.access === "owner" ? v.shared_with ?? [] : [];

  return (
    <div className="grid grid-cols-[minmax(0,1fr)] gap-3 md:gap-5 lg:grid-cols-2">
      {allSpent === 0 && fuel.data!.logs.length === 0 && !service.data!.length && !v.purchase_price_cents && !v.purchase_date ? (
        <TitledBox title="Start the log" icon={Fuel} className="lg:col-span-full">
          {canLog(v) ? <>
            <p className="mb-3 text-muted-foreground">Fuel economy and spending show here after the first entries.</p>
            <div className="flex flex-wrap gap-2">
              <Button asChild><Link to={`/fuel/new?vehicle=${v.id}`}>Add fill-up</Link></Button>
              <Button variant="outline" onClick={() => onTab("service")}>Log service</Button>
            </div>
          </> : <p className="text-muted-foreground">Nothing is logged yet.</p>}
        </TitledBox>
      ) : <>
      <TitledBox title="Fuel economy" note={econ} icon={Fuel}>
        <Facts className="lg:grid-cols-2 lg:gap-y-4" items={[
          ["Last", num(s?.last, 1)],
          ["Average", num(s?.average, 1)],
          ["Best", num(s?.best, 1)],
          ["Worst", num(s?.worst, 1)],
          [`Fuel per ${distanceWord(user.distance_unit)}`, moneyAmount(s?.cost_per_distance, user.currency, 3)],
          ["Fill-ups", num(fuel.data?.logs.length ?? 0)],
        ]} />
      </TitledBox>
      <TitledBox title="Spending" note="All time" icon={Wallet}
        aside={<span className="text-xl font-semibold tabular-nums"><span className="sr-only">Total: </span>{money(allSpent, user.currency)}</span>}>
        <div className="grid gap-3">
          <Split parts={parts} currency={user.currency} className="sm:grid-cols-4 lg:grid-cols-2" />
          {v.access === "owner" && (
            <Facts className="grid-pair border-t pt-2.5" items={[
              ["Purchase price", money(v.purchase_price_cents, user.currency)],
              ["Purchased", civilDate(v.purchase_date)],
            ]} />
          )}
        </div>
      </TitledBox>
      </>}
      <TitledBox title="Scheduled services" icon={CalendarClock} className="lg:col-span-full"
        aside={<button type="button" className="min-h-11 text-sm font-medium underline underline-offset-4" onClick={() => onTab("schedule")}>View schedule</button>}>
        {open.length === 0 ? <p className="text-muted-foreground">Nothing scheduled.</p> : (
          <ul className="-my-1 divide-y">
            {open.slice(0, 6).map((r) => (
              <li key={r.id} className="flex items-center justify-between gap-3 py-2">
                <span className="min-w-0 font-medium wrap-anywhere">{r.title}<span className="block text-sm font-normal text-muted-foreground">{dueText(r)}</span></span>
                <StatusBadge status={r.status} estimated={r.status_estimated} />
              </li>
            ))}
          </ul>
        )}
      </TitledBox>
      {shown("issues") && <IssuesBox v={v} onOpen={() => onTab("issues")} className="lg:col-span-full" />}
      {shown("tires") && <TiresBox v={v} onOpen={() => onTab("tires")} className="lg:col-span-full" />}
      <TimelineLink vehicleId={v.id} className={cn(BOX, "px-3 md:px-5 lg:col-span-full")} />
      {(v.vin || v.notes) && (
        <TitledBox title="Details" icon={ClipboardList} className={sharedWith.length ? undefined : "lg:col-span-full"}>
          <div className="grid gap-2">
            {v.vin && <div><span className="text-muted-foreground">VIN: </span><span className="font-mono wrap-anywhere">{v.vin}</span></div>}
            {v.notes && <p className="whitespace-pre-wrap">{v.notes}</p>}
          </div>
        </TitledBox>
      )}
      {sharedWith.length > 0 && (
        <TitledBox title="Shared with" icon={Users} className={v.vin || v.notes ? undefined : "lg:col-span-full"}>
          <ul className="grid gap-1">
            {sharedWith.map((s) => (
              <li key={s.user_id} className="flex items-center justify-between gap-2">
                <span>{s.username}{s.disabled && <span className="text-muted-foreground"> (disabled)</span>}</span>
                <Badge variant="secondary">{s.level === "log" ? "Can log" : "View only"}</Badge>
              </li>
            ))}
          </ul>
          <p className="mt-2 text-sm text-muted-foreground">An admin manages sharing under Admin, Users.</p>
        </TitledBox>
      )}
    </div>
  );
}

/** A column heading that sorts the fuel table. */
function SortTh({ col, sort, onSort, right, className = "", children }: {
  col: FuelSortKey; sort: FuelSort; onSort: (k: FuelSortKey) => void; right?: boolean; className?: string; children: React.ReactNode;
}) {
  const active = sort.key === col;
  const Icon = !active ? ArrowUpDown : sort.dir === "asc" ? ArrowUp : ArrowDown;
  return (
    <th className={`${className} ${right ? "text-right" : ""}`} aria-sort={active ? (sort.dir === "asc" ? "ascending" : "descending") : undefined}>
      <button type="button" onClick={() => onSort(col)}
        className={`inline-flex min-h-11 items-center gap-1 px-2 font-medium ${right ? "flex-row-reverse text-right" : "text-left"} ${active ? "text-foreground" : "hover:text-foreground"}`}>
        {children}
        <Icon className={`size-3 shrink-0 ${active ? "" : "opacity-40"}`} aria-hidden />
      </button>
    </th>
  );
}

/** Rows drawn at first. A very long log takes seconds to draw on a phone. */
const FUEL_ROWS = 200;

function FuelTab({ v }: { v: Vehicle }) {
  const user = useUser();
  const fuel = useFuel(v.id);
  const [edit, setEdit] = React.useState<FuelLog | null>(null);
  const [err, setErr] = React.useState<unknown>(null);
  const remove = useDelete(setErr);
  const [sort, setSort] = React.useState(loadFuelSort);
  const [all, setAll] = React.useState(false);
  // Only one of the two layouts is built: together they double the work of a long log.
  const phone = useMediaQuery("(max-width: 39.99rem)");
  if (fuel.isLoading) return <Loading />;
  if (loadError(fuel)) return <ErrorBox error={loadError(fuel)} />;
  const logs = sortFuel(withTrip(fuel.data?.logs ?? []), sort);
  const limit = all ? logs.length : FUEL_ROWS;
  const applySort = (s: FuelSort) => {
    setSort(s);
    saveFuelSort(s);
  };
  const onSort = (k: FuelSortKey) => applySort(nextSort(sort, k));
  const econ = economyLabel(fuel.data!.economy_unit);
  // Readings and trips are stored in the vehicle's unit.
  const dist = distanceLabel(v.odometer_unit);

  return (
    <>
      <ErrorBox error={err} />
      {logs.length === 0 ? (
        <EmptyState icon={<Fuel className="size-8" />} title="No fill-ups yet">
          {canLog(v) && <Button asChild className="mt-2"><Link to={`/fuel/new?vehicle=${v.id}`}>Log a fill-up</Link></Button>}
        </EmptyState>
      ) : (
        <>
          {fuel.data!.drop_alert && <DropNotice vehicleId={v.id} alert={fuel.data!.drop_alert} logs={logs} onCheck={setEdit} />}
          <EconomyStrip logs={logs} average={fuel.data!.summary?.average} unit={econ} />
          {phone ? <PhoneFuelLog logs={logs} limit={limit} sort={sort} onSort={applySort} unit={econ} distance={dist} currency={user.currency}
            onEdit={setEdit} note={(l) => <LoggedByNote r={l} />} /> : <div className="relative overflow-x-auto">
            <table className="w-full text-sm">
              <thead className="border-b border-foreground/60 text-left text-sm text-muted-foreground">
                <tr>
                  <SortTh col="date" sort={sort} onSort={onSort}>Date</SortTh>
                  <SortTh col="odometer" sort={sort} onSort={onSort} right>Odometer ({dist})</SortTh>
                  <SortTh col="trip" sort={sort} onSort={onSort} right>Trip ({dist})</SortTh>
                  <SortTh col="economy" sort={sort} onSort={onSort} right>{econ}</SortTh>
                  <SortTh col="total" sort={sort} onSort={onSort} right>Total</SortTh>
                  <SortTh col="volume" sort={sort} onSort={onSort} right>Volume</SortTh>
                  <SortTh col="station" sort={sort} onSort={onSort} className="hidden md:table-cell">Station / grade</SortTh>
                  <th className="p-2"><span className="sr-only">Actions</span></th>
                </tr>
              </thead>
              <tbody className="divide-y">
                {logs.slice(0, limit).map((l) => (
                  <tr key={l.id}>
                    <td className="p-2 whitespace-nowrap">
                      {dateTime(l.filled_at)}
                      {!!l.receipts?.length && (
                        <a href={apiUrl(`api/attachments/${l.receipts[0].id}/file`)} target="_blank" rel="noreferrer"
                          className="ml-1 inline-block align-middle text-muted-foreground" aria-label="View receipt">
                          <Receipt className="size-3.5" aria-hidden />
                        </a>
                      )}
                      <span className="block"><LoggedByNote r={l} /></span>
                    </td>
                    <td className="p-2 text-right tabular-nums">
                      {l.odometer != null ? num(l.odometer) : "—"}
                    </td>
                    <td className="p-2 text-right tabular-nums">{l.trip != null ? num(l.trip, 1) : "—"}</td>
                    <td className="p-2 text-right font-medium tabular-nums">
                      {num(l.economy, 1)}
                      {!l.is_full && <Badge variant="secondary" className="ml-1">partial</Badge>}
                      {l.missed_previous && <Badge variant="warning" className="ml-1">missed</Badge>}
                      {l.unusual_tank && <Badge variant="secondary" className="ml-1">unusual</Badge>}
                    </td>
                    <td className="p-2 text-right tabular-nums">{money(l.total_cost_cents, user.currency)}</td>
                    <td className="p-2 text-right tabular-nums">{num(l.volume, 2)} {volumeLabel(l.volume_unit)}</td>
                    <td className="hidden p-2 text-muted-foreground md:table-cell">{[l.station, l.fuel_grade].filter(Boolean).join(", ") || "—"}</td>
                    <td className="p-2 text-right whitespace-nowrap">
                      {l.can_edit && <>
                        <Button variant="ghost" size="icon" aria-label="Edit fill-up" onClick={() => setEdit(l)}><Pencil /></Button>
                        <Button variant="ghost" size="icon" aria-label="Delete fill-up" onClick={() => remove(`api/fuel/${l.id}`, "fill-up")}><Trash2 /></Button>
                      </>}
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>}
          {logs.length > limit && (
            <Button variant="outline" className="mt-4" onClick={() => setAll(true)}>Show all {num(logs.length)} fill-ups</Button>
          )}
        </>
      )}
      <p className="mt-2 text-xs text-muted-foreground">
        Economy is calculated between full fill-ups. Partial fills count toward the next full one; a missed fill breaks the chain.
      </p>
      <Dialog open={!!edit} onClose={() => setEdit(null)} title="Edit fill-up">
        {edit && (
          <>
            <FuelForm vehicleId={v.id} existing={edit} onSaved={() => setEdit(null)} />
            <div className="mt-4 border-t pt-4">
              <Button variant="destructive" onClick={async () => { if (await remove(`api/fuel/${edit.id}`, "fill-up")) setEdit(null); }}><Trash2 /> Delete fill-up</Button>
            </div>
          </>
        )}
      </Dialog>
    </>
  );
}

const partText = (p: Part, currency: string) =>
  `${p.quantity > 1 ? `${p.quantity}× ` : ""}${p.name}` +
  `${p.brand ? ` (${p.brand})` : ""}${p.part_number ? ` #${p.part_number}` : ""}` +
  `${p.unit_cost_cents != null ? `, ${money(p.unit_cost_cents, currency)}` : ""}`;

type ServiceKind = "all" | "maintenance" | "repair";
const SERVICE_KINDS: [ServiceKind, string][] = [["all", "All"], ["maintenance", "Maintenance"], ["repair", "Repairs"]];

function ServiceTab({ v }: { v: Vehicle }) {
  const user = useUser();
  const service = useService(v.id);
  const [edit, setEdit] = React.useState<ServiceRecord | "new" | null>(null);
  const [viewing, setViewing] = React.useState<ServiceRecord | null>(null);
  const [err, setErr] = React.useState<unknown>(null);
  const remove = useDelete(setErr);
  const [view, setView] = useViewMode("vet-service-view");
  const [kind, setKind] = React.useState<ServiceKind>("all");
  const warranty = useRecordWarranties(v.id, "service_record_id");
  if (service.isLoading) return <Loading />;
  if (loadError(service)) return <ErrorBox error={loadError(service)} />;
  const records = service.data ?? [];
  // Nothing to choose between until there are both.
  const both = records.some((r) => r.repair) && records.some((r) => !r.repair);
  const listed = both && kind !== "all" ? records.filter((r) => r.repair === (kind === "repair")) : records;
  const rec = edit !== "new" ? edit : null;

  // The same buttons in both layouts.
  const actions = (r: ServiceRecord) =>
    r.can_edit ? (
      <span className="flex">
        <Button variant="ghost" size="sm" aria-label="Edit service" onClick={() => setEdit(r)}>Edit</Button>
        <Button variant="ghost" size="sm" aria-label="Delete service" onClick={() => remove(`api/service/${r.id}`, "service record", " Scheduled services it marked as done are not changed back.")}>Delete</Button>
      </span>
    ) : (
      <Button variant="ghost" size="sm" aria-label="View receipts" onClick={() => setViewing(r)}>Receipts</Button>
    );
  const entries = listed.map((r) => ({
    key: r.id,
    title: r.type_name,
    badge: r.repair ? <Badge variant="outline" className="shrink-0">Repair</Badge> : undefined,
    details: [
      // "at" keeps the year and the mileage apart.
      civilDate(r.service_date) + (r.odometer != null ? ` at ${num(r.odometer)} ${distanceLabel(v.odometer_unit)}` : ""),
      r.performed_by === "diy" ? "DIY" : r.shop_name || "Shop",
    ].filter(Boolean).join(", "),
    note: <><LoggedByNote r={r} />{warranty.lines(r.id)}</>,
    body: (
      <>
        {r.parts.length > 0 && (
          <ul className="mt-2 text-sm">
            {r.parts.map((p, i) => (
              <li key={i} className="text-muted-foreground">{partText(p, user.currency)}</li>
            ))}
          </ul>
        )}
        {r.notes && <p className="mt-2 whitespace-pre-wrap text-sm">{r.notes}</p>}
      </>
    ),
    summary: [...r.parts.map((p) => p.name), r.notes].filter(Boolean).join(", "),
    cost: money(r.cost_cents, user.currency),
    actions: <span className="flex">{r.can_edit && warranty.button(r.id)}{actions(r)}</span>,
  }));

  return (
    <>
      <div className="mb-3 flex flex-wrap justify-end gap-2">
        <HistoryButton v={v} />
        {records.length > 0 && <ViewToggle label="Service layout" view={view} onChange={setView} />}
        {canLog(v) && <Button onClick={() => setEdit("new")}><Plus /> Log service</Button>}
      </div>
      <ErrorBox error={err} />
      {both && (
        <div role="group" aria-label="Show" className="mb-4 flex flex-wrap gap-2">
          {SERVICE_KINDS.map(([k, label]) => <Chip key={k} on={kind === k} onClick={() => setKind(k)}>{label}</Chip>)}
        </div>
      )}
      {records.length === 0 ? (
        <EmptyState icon={<Wrench className="size-8" />} title="No service records">Log oil changes, repairs and inspections here.</EmptyState>
      ) : (
        <EntryViews view={view} entries={entries} />
      )}
      {warranty.dialog}
      <Dialog open={edit !== null} onClose={() => setEdit(null)} title={rec ? "Edit service" : "Log service"} wide>
        {edit !== null && (
          <>
            <ServiceForm vehicleId={v.id} record={rec ?? undefined} isOwner={v.access === "owner"} onSaved={() => setEdit(null)} />
            {rec && (
              <div className="mt-6 border-t pt-4">
                <h3 className="mb-2 text-sm font-semibold">Receipts and photos</h3>
                <Attachments vehicleId={v.id} serviceRecordId={rec.id} kind="receipt" canUpload={rec.can_edit} />
              </div>
            )}
          </>
        )}
      </Dialog>
      <Dialog open={!!viewing} onClose={() => setViewing(null)} title="Receipts and photos">
        {viewing && <Attachments vehicleId={v.id} serviceRecordId={viewing.id} kind="receipt" canUpload={false} />}
      </Dialog>
    </>
  );
}

const upgradeBadge = { planned: "secondary", installed: "success", removed: "outline" } as const;

const upgradeDetails = (u: Upgrade) =>
  [u.category, u.brand, u.part_number && `#${u.part_number}`].filter(Boolean).join(", ");

const upgradeDates = (u: Upgrade) =>
  [
    u.install_date && `Installed ${civilDate(u.install_date)}${u.install_odometer != null ? ` at ${num(u.install_odometer)}` : ""}.`,
    u.removed_date && `Removed ${civilDate(u.removed_date)}.`,
  ].filter(Boolean).join(" ");

function UpgradesTab({ v }: { v: Vehicle }) {
  const user = useUser();
  const upgrades = useUpgrades(v.id);
  const [edit, setEdit] = React.useState<Upgrade | "new" | null>(null);
  const [viewing, setViewing] = React.useState<Upgrade | null>(null);
  const [err, setErr] = React.useState<unknown>(null);
  const [view, setView] = useViewMode("vet-upgrades-view");
  const warranty = useRecordWarranties(v.id, "upgrade_id");
  const remove = useDelete(setErr);
  if (upgrades.isLoading) return <Loading />;
  if (loadError(upgrades)) return <ErrorBox error={loadError(upgrades)} />;
  const list = upgrades.data?.upgrades ?? [];
  const up = edit !== "new" ? edit : null;
  const installedCost = list.filter((u) => u.status === "installed").reduce((a, u) => a + (u.cost_cents ?? 0), 0);

  // The same buttons in both layouts.
  const actions = (u: Upgrade) =>
    u.can_edit ? (
      <span className="flex">
        <Button variant="ghost" size="icon" aria-label="Edit upgrade" onClick={() => setEdit(u)}><Pencil /></Button>
        <Button variant="ghost" size="icon" aria-label="Delete upgrade" onClick={() => remove(`api/upgrades/${u.id}`, "upgrade")}><Trash2 /></Button>
      </span>
    ) : (
      <Button variant="ghost" size="icon" aria-label="View photos" onClick={() => setViewing(u)}><Eye /></Button>
    );

  const entries = list.map((u) => ({
    key: u.id,
    title: u.name,
    badge: <Badge variant={upgradeBadge[u.status]} className="shrink-0 whitespace-nowrap capitalize">{u.status}</Badge>,
    details: [upgradeDetails(u) && `${upgradeDetails(u)}.`, upgradeDates(u)].filter(Boolean).join(" "),
    note: warranty.lines(u.id),
    cost: money(u.cost_cents, user.currency),
    actions: <span className="flex">{u.can_edit && warranty.button(u.id)}{actions(u)}</span>,
  }));

  return (
    <>
      <div className="mb-3 flex flex-wrap items-center justify-between gap-2">
        <span className="text-sm text-muted-foreground">Installed total: <strong className="text-foreground">{money(installedCost, user.currency)}</strong></span>
        <div className="ml-auto flex flex-wrap items-center justify-end gap-2">
          {list.length > 0 && <ViewToggle label="Upgrade layout" view={view} onChange={setView} />}
          {v.access === "owner" && <Button onClick={() => setEdit("new")}><Plus /> Add upgrade</Button>}
        </div>
      </div>
      <ErrorBox error={err} />
      {list.length === 0 ? (
        <EmptyState icon={<Zap className="size-8" />} title="No upgrades yet">Track planned, installed and removed modifications.</EmptyState>
      ) : (
        <EntryViews view={view} entries={entries} />
      )}
      {warranty.dialog}
      <Dialog open={edit !== null} onClose={() => setEdit(null)} title={up ? "Edit upgrade" : "Add upgrade"} wide>
        {edit !== null && (
          <>
            <UpgradeForm vehicleId={v.id} upgrade={up ?? undefined} categories={upgrades.data?.categories ?? []} onSaved={() => setEdit(null)} />
            {up && (
              <div className="mt-6 border-t pt-4">
                <h3 className="mb-2 text-sm font-semibold">Photos and receipts</h3>
                <Attachments vehicleId={v.id} upgradeId={up.id} kind="photo" />
              </div>
            )}
          </>
        )}
      </Dialog>
      <Dialog open={!!viewing} onClose={() => setViewing(null)} title="Photos and receipts">
        {viewing && <Attachments vehicleId={v.id} upgradeId={viewing.id} kind="photo" canUpload={false} />}
      </Dialog>
    </>
  );
}

function ExpensesTab({ v }: { v: Vehicle }) {
  const user = useUser();
  const q = useExpenses(v.id);
  const [edit, setEdit] = React.useState<Expense | "new" | null>(null);
  const [editRec, setEditRec] = React.useState<ExpenseRecurrence | null>(null);
  const [err, setErr] = React.useState<unknown>(null);
  const remove = useDelete(setErr);
  const confirm = useConfirm();
  const refresh = useRefresh();
  if (q.isLoading) return <Loading />;
  if (loadError(q) || !q.data) return <ErrorBox error={loadError(q)} />;
  const list = q.data;
  const owner = list.access === "owner";
  const canAdd = list.access !== "view";
  const exp = edit !== "new" ? edit : null;
  const from = last12From(), today = todayISO();
  const recent = list.expenses.filter((x) => x.expense_date >= from && x.expense_date <= today).reduce((a, x) => a + x.amount_cents, 0);
  const allTime = list.expenses.reduce((a, x) => a + x.amount_cents, 0);
  const stop = async (r: ExpenseRecurrence) => {
    if (!confirm(`Stop repeating ${r.category_name}? Entries already added are kept.`)) return;
    try {
      await del(`api/expense-recurrences/${r.id}`);
      refresh();
    } catch (e) {
      setErr(e);
    }
  };

  return (
    <>
      <div className="mb-3 flex flex-wrap items-center justify-between gap-2">
        <span className="text-sm text-muted-foreground">
          Last 12 months: <strong className="text-foreground">{money(recent, user.currency)}</strong>.
          {" "}All time: <strong className="text-foreground">{money(allTime, user.currency)}</strong>
        </span>
        {canAdd && <Button className="ml-auto" onClick={() => setEdit("new")}><Plus /> Add expense</Button>}
      </div>
      {!owner && (
        <Notice className="mb-3">
          {list.access === "log" ? "You can add expenses in the categories the owner shares, and change the ones you added." : "You have view-only access."}
        </Notice>
      )}
      <ErrorBox error={err} />
      {owner && list.recurrences.length > 0 && (
        <Card className="mb-3">
          <CardHeader><CardTitle>Repeating</CardTitle></CardHeader>
          <CardContent className="pt-0">
            <ul className="divide-y">
              {list.recurrences.map((r) => (
                <li key={r.id} className="flex flex-wrap items-center justify-between gap-2 py-2 text-sm">
                  <span>
                    <span className="font-medium">{r.category_name}</span>
                    {r.vendor && <span className="text-muted-foreground">, {r.vendor}</span>}
                    <span className="block text-xs text-muted-foreground">
                      {intervalLabel(r.interval_months)}, {r.next_date ? `next ${civilDate(r.next_date)}` : `ended ${civilDate(r.end_date)}`}
                    </span>
                  </span>
                  <span className="flex items-center gap-1">
                    <span className="mr-2 font-semibold tabular-nums">{money(r.amount_cents, user.currency)}</span>
                    <Button variant="ghost" size="icon" aria-label={`Edit repeating ${r.category_name}`} onClick={() => setEditRec(r)}><Pencil /></Button>
                    <Button variant="ghost" size="sm" onClick={() => stop(r)}>Stop</Button>
                  </span>
                </li>
              ))}
            </ul>
          </CardContent>
        </Card>
      )}
      {list.expenses.length === 0 ? (
        <EmptyState icon={<Receipt className="size-8" />} title="No other expenses yet">
          Insurance, registration, tolls, parking, washes and loan payments count toward cost per {distanceLabel(user.distance_unit)}.
        </EmptyState>
      ) : (
        <div className="relative overflow-x-auto">
          <table className="w-full text-sm">
            <thead className="border-b border-foreground/60 text-left text-sm text-muted-foreground">
              <tr>
                <th className="p-2">Date</th>
                <th className="p-2">Category</th>
                <th className="hidden p-2 sm:table-cell">Paid to</th>
                <th className="p-2 text-right">Amount</th>
                <th className="p-2"><span className="sr-only">Actions</span></th>
              </tr>
            </thead>
            <tbody className="divide-y">
              {list.expenses.map((x) => (
                <tr key={x.id}>
                  <td className="p-2 whitespace-nowrap">{civilDate(x.expense_date)}</td>
                  <td className="p-2">
                    {x.category_name}
                    {x.recurring && <Badge variant="secondary" className="ml-1">repeating</Badge>}
                    <span className="block"><LoggedByNote r={x} /></span>
                  </td>
                  <td className="hidden p-2 text-muted-foreground sm:table-cell">{x.vendor ?? "—"}</td>
                  <td className="p-2 text-right font-medium tabular-nums">{money(x.amount_cents, user.currency)}</td>
                  <td className="p-2 text-right whitespace-nowrap">
                    {x.can_edit && (
                      <>
                        <Button variant="ghost" size="icon" aria-label="Edit expense" onClick={() => setEdit(x)}><Pencil /></Button>
                        <Button variant="ghost" size="icon" aria-label="Delete expense" className="hidden sm:inline-flex" onClick={() => remove(`api/expenses/${x.id}`, "expense")}><Trash2 /></Button>
                      </>
                    )}
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}
      <Dialog open={edit !== null} onClose={() => setEdit(null)} title={exp ? "Edit expense" : "Add expense"} wide>
        {edit !== null && (
          <>
            <ExpenseForm vehicleId={v.id} list={list} expense={exp ?? undefined} onSaved={() => setEdit(null)} />
            {exp && (
              <div className="mt-6 border-t pt-4">
                <h3 className="mb-2 text-sm font-semibold">Receipts</h3>
                <Attachments vehicleId={v.id} expenseId={exp.id} kind="receipt" canUpload={exp.can_edit} />
              </div>
            )}
            {exp && (
              <div className="mt-4 border-t pt-4">
                <Button variant="destructive" onClick={async () => { if (await remove(`api/expenses/${exp.id}`, "expense")) setEdit(null); }}><Trash2 /> Delete expense</Button>
              </div>
            )}
          </>
        )}
      </Dialog>
      <Dialog open={!!editRec} onClose={() => setEditRec(null)} title="Edit repeating expense">
        {editRec && <RecurrenceForm list={list} recurrence={editRec} onSaved={() => setEditRec(null)} />}
      </Dialog>
    </>
  );
}

/** Reminder list with complete/edit/delete; shared by the vehicle page and the Service page. */
export function ReminderList({ reminders, showVehicle, view = "grid" }: { reminders: Reminder[]; showVehicle?: boolean; view?: ViewMode }) {
  const [edit, setEdit] = React.useState<Reminder | null>(null);
  const [complete, setComplete] = React.useState<Reminder | null>(null);
  const [dateOnly, setDateOnly] = React.useState(false);
  const [err, setErr] = React.useState<unknown>(null);
  const remove = useDelete(setErr);
  const vehicles = useVehicles();
  const groups = groupByVehicle([...reminders].sort(byUrgency));

  // The same buttons in both layouts; a row on a phone has room for icons only.
  const actions = (r: Reminder, row = false) => {
    if (r.kind === "tires") return <Button variant="outline" size="sm" asChild><Link to={`/vehicles/${r.vehicle_id}?tab=tires`}>View tires</Link></Button>;
    const canComplete = !r.completed && r.access !== "view";
    const canManage = (r.access ?? "owner") === "owner";
    if (!canComplete && !canManage) return null;
    return (
      <>
        {canComplete && (
          <Button variant="outline" size="sm" className={row ? "max-sm:w-11 max-sm:px-0" : undefined} onClick={() => { setDateOnly(false); setComplete(r); }}>
            <CheckCircle2 /> <span className={row ? "max-sm:sr-only" : undefined}>Mark done</span>
          </Button>
        )}
        {canManage && (
          <div className="ml-auto flex gap-1">
            <Button variant="ghost" size="icon" aria-label={`Edit ${r.title}`} onClick={() => setEdit(r)}><Pencil /></Button>
            <Button variant="ghost" size="icon" aria-label={`Delete ${r.title}`} onClick={() => remove(`api/reminders/${r.id}`, "scheduled service")}><Trash2 /></Button>
          </div>
        )}
      </>
    );
  };

  return (
    <>
      <ErrorBox error={err} />
      {groups.length === 0 ? (
        <EmptyState icon={<CalendarClock className="size-8" />} title="No scheduled services">
          Schedule recurring maintenance by mileage, time, or whichever comes first.
        </EmptyState>
      ) : (
        <div className="grid gap-6">
          {groups.map((g) => {
            const projected = g.items.find((r) => !r.completed && (r.estimate || r.estimate_unavailable === "stale"));
            const list = g.items.map((r) => {
              if (r.completed || r.status !== "ok") return <ReminderCard key={r.id} r={r} actions={actions(r)} />;
              return <FoldedService key={r.id} r={r}><ReminderCard r={r} actions={actions(r)} bare /></FoldedService>;
            });
            return showVehicle ? (
              <VehicleBox key={g.vehicleId} name={g.name} vehicleId={g.vehicleId} vehicle={vehicles.data?.find((v) => v.id === g.vehicleId)} items={g.items} projected={projected}>
                {/* The strip above ends in an edge of its own. */}
                <div className="grid gap-x-10 lg:grid-cols-2 [&>*:first-child]:border-t-0 lg:[&>*:nth-child(2)]:border-t-0">{list}</div>
              </VehicleBox>
            ) : (
              <section key={g.vehicleId} className="grid gap-2" aria-label={g.name}>
                {projected && <EstimateNote r={projected} />}
                {view === "list"
                  ? <ReminderRows items={g.items} actions={(r) => actions(r, true)} />
                  : <div className="grid gap-x-10 lg:grid-cols-2">{list}</div>}
              </section>
            );
          })}
        </div>
      )}
      <Dialog open={!!edit} onClose={() => setEdit(null)} title="Edit scheduled service">
        {edit && <ReminderForm reminder={edit} onSaved={() => setEdit(null)} />}
      </Dialog>
      <Dialog open={!!complete} onClose={() => setComplete(null)} title={dateOnly ? "Mark as done" : "Log service"} wide>
        {complete && <MarkDone key={complete.id} reminder={complete} dateOnly={dateOnly} setDateOnly={setDateOnly} onDone={() => setComplete(null)} />}
      </Dialog>
    </>
  );
}

/** A service with nothing to do yet: one line until opened. */
function FoldedService({ r, children }: { r: Reminder; children: React.ReactNode }) {
  return (
    <details className="group/ok border-t">
      <summary className="flex min-h-11 list-none items-center gap-2 py-2 focus-visible:outline-2 focus-visible:outline-ring [&::-webkit-details-marker]:hidden">
        <h3 className="min-w-0 flex-1 font-semibold leading-snug wrap-anywhere">{r.title}</h3>
        <span className="shrink-0 text-sm tabular-nums text-muted-foreground">{scheduleFacts(r).due.value}</span>
        <StatusBadge status={r.status} estimated={r.status_estimated} />
        <ChevronDown className="size-4 shrink-0 text-muted-foreground group-open/ok:rotate-180" aria-hidden />
      </summary>
      <div className="[&>*]:border-t-0">{children}</div>
    </details>
  );
}

/**
 * "Mark done" logs the work: the service form, already filled in. Moving the
 * date without a record stays one step away, and what was typed is kept.
 */
function MarkDone({ reminder, dateOnly, setDateOnly, onDone }: { reminder: Reminder; dateOnly: boolean; setDateOnly: (v: boolean) => void; onDone: () => void }) {
  // The form starts on the reminder's type, so the list of types has to be there first.
  const types = useServiceTypes(reminder.vehicle_id);
  const repeats = reminder.interval_distance || reminder.interval_months;
  return (
    <div className="grid gap-4">
      <div className="grid justify-items-start gap-1 text-sm">
        <p>
          {dateOnly ? "No service record is written for " : "Saving this marks "}
          <strong>{reminder.title}</strong> on {reminder.vehicle_name}{dateOnly ? "." : repeats ? " done and schedules the next one." : " done."}
        </p>
        <Button variant="link" className="h-auto min-h-6 whitespace-normal px-0 pointer-coarse:min-h-11" onClick={() => setDateOnly(!dateOnly)}>
          {dateOnly ? "Log a service record instead" : repeats ? "Just move the date, without a record" : "Just mark it done, without a record"}
        </Button>
      </div>
      {dateOnly && <CompleteForm reminder={reminder} onDone={onDone} />}
      <div hidden={dateOnly}>
        {types.isLoading ? <Loading /> : loadError(types) ? <ErrorBox error={loadError(types)} /> :
          <ServiceForm vehicleId={reminder.vehicle_id} reminderId={reminder.id} defaultTypeId={reminder.service_type_id ?? undefined} suggest={reminder.service_type_id ? undefined : reminder.title}
            isOwner={(reminder.access ?? "owner") === "owner"} onSaved={onDone} />}
      </div>
    </div>
  );
}

function CompleteForm({ reminder, onDone }: { reminder: Reminder; onDone: () => void }) {
  const refresh = useRefresh();
  const [date, setDate] = React.useState(todayISO());
  const [odo, setOdo] = React.useState("");
  const [err, setErr] = React.useState<unknown>(null);
  const [busy, setBusy] = React.useState(false);
  const [missingDate, setMissingDate] = React.useState(false);
  const [badOdo, setBadOdo] = React.useState(false);
  const submit = async (e: React.FormEvent) => {
    e.preventDefault();
    setErr(null);
    setMissingDate(!date);
    if (!date) return;
    const reading = parseNumber(odo, "whole");
    setBadOdo(reading === undefined);
    if (reading === undefined) return;
    setBusy(true);
    try {
      await post(`api/reminders/${reminder.id}/complete`, { date, odometer: reading });
      refresh();
      onDone();
    } catch (x) {
      setErr(x);
    } finally {
      setBusy(false);
    }
  };
  const repeats = reminder.interval_distance || reminder.interval_months;
  return (
    <form onSubmit={submit} className="grid gap-4">
      <ErrorBox error={err} />
      <p className="text-sm text-muted-foreground">
        {repeats ? "The next due point is scheduled from this date and odometer." : "This one-off reminder will be closed."}
      </p>
      <div className="grid grid-cols-2 gap-3">
        <Field label="Done on" htmlFor="c_date" error={missingDate && !date ? "Enter the date it was done" : undefined}><Input id="c_date" type="date" value={date} onChange={(e) => setDate(e.target.value)} /></Field>
        <Field label={`Odometer (${reminder.odometer_unit})`} htmlFor="c_odo" hint="Optional; defaults to latest reading" error={badOdo ? UNREADABLE_WHOLE : undefined}>
          <Input id="c_odo" inputMode="numeric" value={odo} onChange={(e) => setOdo(e.target.value)} />
        </Field>
      </div>
      <Button type="submit" disabled={busy}>Mark done</Button>
    </form>
  );
}

function ScheduleTab({ v }: { v: Vehicle }) {
  const reminders = useReminders(v.id);
  const [adding, setAdding] = React.useState(false);
  const [view, setView] = useViewMode("vet-schedule-view");
  if (reminders.isLoading) return <Loading />;
  if (loadError(reminders)) return <ErrorBox error={loadError(reminders)} />;
  return (
    <>
      <div className="mb-3 flex flex-wrap justify-end gap-2">
        {!!reminders.data?.length && <ViewToggle label="Schedule layout" view={view} onChange={setView} />}
        {v.access === "owner" && <Button onClick={() => setAdding(true)}><Plus /> Schedule service</Button>}
      </div>
      <ReminderList reminders={reminders.data ?? []} view={view} />
      <Dialog open={adding} onClose={() => setAdding(false)} title="Schedule service">
        {adding && <ReminderForm vehicleId={v.id} onSaved={() => setAdding(false)} />}
      </Dialog>
    </>
  );
}

