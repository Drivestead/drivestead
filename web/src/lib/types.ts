import type { Feature } from "./features";

// Shapes returned by the Go API (see internal/app/*.go DTOs).

export type Role = "admin" | "user";
export type MFAMethod = "none" | "totp" | "email";

/** A highlight color. The colors themselves are in index.css. */
export type Accent = "ink" | "blue" | "teal" | "indigo" | "purple" | "magenta";

export interface User {
  id: number;
  username: string;
  email: string | null;
  email_verified: boolean;
  role: Role;
  mfa_method: MFAMethod;
  has_password: boolean;
  distance_unit: "mi" | "km";
  volume_unit: "gal_us" | "l";
  economy_unit: "mpg_us" | "l_100km" | "km_l";
  currency: string;
  timezone: string;
  fuel_tracking: "odometer" | "trip";
  reminder_lead_distance: number;
  reminder_lead_days: number;
  reminder_overdue_distance: number;
  reminder_overdue_days: number;
  notify_email: boolean;
  hide_archived: boolean;
  /** How the vehicles look at the top of Home. */
  home_vehicles: "road" | "bars" | "photos" | "table";
  accent: Accent;
  disabled: boolean;
  created_at: number;
  /** Admin user list only. */
  vehicle_access?: VehicleAccessSummary;
}

/** The caller's level on a vehicle. */
export type AccessLevel = "owner" | "log" | "view";
export type GrantLevel = "view" | "log";

/** Who entered a record and whether the caller may change it. */
export interface LoggedBy {
  created_by: number | null;
  logged_by: string;
  can_edit: boolean;
}

export interface VehicleAccessSummary {
  mode: "own" | "all" | "specific";
  all_level?: GrantLevel;
  vehicle_count: number;
}

export interface VehicleAccessConfig {
  mode: "own" | "all" | "specific";
  all_level: GrantLevel | null;
  grants: { vehicle_id: number; level: GrantLevel }[];
}

export interface AdminVehicle {
  id: number;
  name: string;
  owner_id: number;
  owner_username: string;
  archived: boolean;
}

export interface Me {
  user: User;
  csrf_token: string;
  auth_method: string;
  email_ready: boolean;
  /** An admin on a password-only session: the server refuses the admin pages. */
  admin_needs_2fa: boolean;
  /** Features an admin has left out of the menus. */
  hidden_features: Feature[];
  version: string;
}

export interface AuthConfig {
  needs_setup: boolean;
  password_login_enabled: boolean;
  remember_device: boolean;
  passkeys: boolean;
  oidc: { name: string } | null;
  saml: { name: string } | null;
  source_url: string;
  /** How long an emailed sign-in or verification code stays valid. */
  email_code_ttl_seconds: number;
}

export interface Vehicle {
  id: number;
  year: number | null;
  make: string;
  model: string;
  trim: string | null;
  vin: string | null;
  plate: string | null;
  odometer_unit: "mi" | "km";
  purchase_date: string | null;
  purchase_price_cents: number | null;
  purchase_odometer: number | null;
  notes: string | null;
  archived: boolean;
  cover_attachment_id: number | null;
  current_odometer: number;
  access: AccessLevel;
  /** Set when the caller isn't the owner. */
  owner_username?: string;
  /** Owner only, on the single-vehicle request. */
  shared_with?: { user_id: number; username: string; level: GrantLevel; disabled: boolean }[];
}

export interface FuelLog extends LoggedBy {
  id: number;
  vehicle_id: number;
  filled_at: number;
  odometer: number | null;
  trip_distance: number | null;
  volume: number;
  volume_unit: "gal_us" | "l";
  price_per_unit: number;
  total_cost: number;
  total_cost_cents: number;
  is_full: boolean;
  missed_previous: boolean;
  /** Left out of the fuel economy drop alert. */
  unusual_tank: boolean;
  station: string | null;
  fuel_grade: string | null;
  notes: string | null;
  economy: number | null;
  segment_distance: number | null;
  receipts?: { id: number; has_thumb: boolean }[];
}

export interface EconomySummary {
  segments: number;
  distance: number;
  liters: number;
  last: number | null;
  average: number | null;
  best: number | null;
  worst: number | null;
  cost_per_distance: number | null;
}

export interface FuelList {
  logs: FuelLog[];
  summary: EconomySummary;
  economy_unit: User["economy_unit"];
  /** The open fuel economy drop alert, sent to the vehicle's owner only. */
  drop_alert: DropAlert | null;
}

export interface DropAlert {
  usual: number;
  recent: number;
  percent: number;
  economy_unit: User["economy_unit"];
  fill_ids: number[];
}

export interface Named {
  id: number;
  name: string;
}

export interface FuelDefaults {
  last_vehicle_id: number | null;
  default_vehicle_id: number | null;
  vehicles: {
    vehicle_id: number;
    last_odometer: number | null;
    last_filled_at: number | null;
    last_volume_unit: string | null;
    last_price_per_unit: number | null;
    last_fuel_grade: string | null;
    max_odometer: number;
  }[];
  stations: Named[];
  grades: Named[];
  fuel_tracking: "odometer" | "trip";
  volume_unit: "gal_us" | "l";
}

export interface ServiceType {
  id: number;
  name: string;
  archived: boolean;
}

export interface Part {
  name: string;
  brand: string | null;
  part_number: string | null;
  quantity: number;
  unit_cost_cents: number | null;
}

export interface ServiceRecord extends LoggedBy {
  id: number;
  vehicle_id: number;
  service_type_id: number;
  type_name: string;
  service_date: string;
  odometer: number | null;
  performed_by: "diy" | "shop";
  shop_name: string | null;
  cost_cents: number;
  notes: string | null;
  parts: Part[];
  /** Something that broke, rather than maintenance. */
  repair: boolean;
}

export interface Upgrade extends LoggedBy {
  id: number;
  vehicle_id: number;
  category: string;
  name: string;
  brand: string | null;
  part_number: string | null;
  cost_cents: number | null;
  status: "planned" | "installed" | "removed";
  install_date: string | null;
  install_odometer: number | null;
  removed_date: string | null;
  removed_odometer: number | null;
  notes: string | null;
}

export interface Warranty {
  id: number;
  vehicle_id: number;
  vehicle_name: string;
  name: string;
  service_record_id: number | null;
  upgrade_id: number | null;
  record_name: string; // empty for a whole-vehicle warranty
  record_date: string;
  end_date: string | null;
  end_odometer: number | null;
  notes: string | null;
  odometer_unit: string;
  status: "covered" | "ending" | "expired";
  removed: boolean;
  distance_remaining: number | null;
  days_remaining: number | null;
  status_estimated: boolean;
  estimate: ReminderEstimate | null;
  can_edit: boolean;
}

export type ReminderStatus = "ok" | "upcoming" | "due" | "overdue";

/** Mileage projection for a distance-based reminder (vehicle odometer unit). */
export interface ReminderEstimate {
  due_date: string; // predicted YYYY-MM-DD the due odometer is reached
  days_remaining: number; // negative: probably passed that many days ago
  distance_remaining: number; // from today's estimated odometer
  odometer: number; // estimated odometer today
  rate_per_day: number;
  confidence: "high" | "medium" | "low";
  reason?: string;
  readings: number;
  span_days: number;
  last_reading_date: string;
}

export interface Reminder {
  /** Below zero for the line about the tires. */
  id: number;
  /** "tires" for the line worked out from the tires, which can't be edited or marked done. */
  kind?: "tires";
  vehicle_id: number;
  vehicle_name: string;
  title: string;
  service_type_id: number | null;
  due_mode: "distance" | "date" | "either";
  due_odometer: number | null;
  due_date: string | null;
  interval_distance: number | null;
  interval_months: number | null;
  completed: boolean;
  notes: string | null;
  status: ReminderStatus;
  distance_remaining: number | null;
  days_remaining: number | null;
  odometer_unit: "mi" | "km";
  /** True when status comes from the mileage projection, not a recorded reading. */
  status_estimated: boolean;
  estimate: ReminderEstimate | null;
  /** Reason code when an open distance-based reminder has no projection. */
  estimate_unavailable?: string;
  /** With reason "stale": the date of the last odometer reading. */
  last_reading_date?: string;
  access?: AccessLevel;
}

/** A problem noticed on a vehicle, open until fixed_on is set. */
export interface Issue extends LoggedBy {
  id: number;
  vehicle_id: number;
  vehicle_name: string;
  title: string;
  notes: string | null;
  priority: "low" | "normal" | "high";
  noticed_on: string;
  odometer: number | null;
  fixed_on: string | null;
  service_record_id: number | null;
  service_name: string;
  service_date: string;
  files: number;
}

export interface Attachment extends LoggedBy {
  id: number;
  vehicle_id: number;
  service_record_id: number | null;
  upgrade_id: number | null;
  fuel_log_id: number | null;
  expense_id: number | null;
  issue_id: number | null;
  kind: "photo" | "receipt";
  mime_type: string;
  original_name: string | null;
  size_bytes: number;
  has_thumb: boolean;
  is_cover: boolean;
  created_at: number;
}

export type DocumentType = "registration" | "insurance" | "inspection" | "emissions" | "title" | "warranty" | "other";

export interface DocumentFile {
  id: number;
  document_id: number;
  mime_type: string;
  original_name: string | null;
  size_bytes: number;
  sha256: string;
  width: number | null;
  height: number | null;
  has_thumb: boolean;
  created_at: number;
}

export interface VehicleDocument {
  id: number;
  vehicle_id: number;
  vehicle_name: string;
  doc_type: DocumentType;
  label: string | null;
  number: string | null;
  issuer: string | null;
  issued_on: string | null;
  expires_on: string | null;
  remind_days: number | null;
  notes: string | null;
  /** ok | upcoming (expires soon) | due (expires today) | overdue (expired) */
  status: ReminderStatus;
  days_remaining: number | null;
  can_edit: boolean;
  files: DocumentFile[];
  created_at: number;
  updated_at: number;
}

export interface MonthBucket {
  month: string;
  fuel_cents: number;
  service_cents: number;
  upgrade_cents: number;
  expense_cents: number;
  volume: number;
  distance: number;
  economy: number | null;
}

/** What one period cost and how far it went. */
export interface Spend {
  fuel_cents: number;
  service_cents: number;
  upgrade_cents: number;
  expense_cents: number;
  total_cents: number;
  fill_ups: number;
  volume: number;
  distance: number;
  avg_price_per_unit?: number;
  cost_per_distance?: number;
  fuel_cost_per_distance?: number;
  distance_estimated: boolean;
  cost_estimated?: boolean;
  no_fuel: boolean;
}

export interface Dashboard {
  units: { distance: string; volume: string; economy: string; currency: string };
  /** The calendar year. */
  ytd: Spend & { year: number };
  /** The months of the monthly chart; from is their first day. */
  last_12_months: Spend & { from: string };
  overall_economy: number | null;
  vehicles: {
    vehicle_id: number;
    name: string;
    current_odometer: number;
    odometer_unit: string;
    last_economy: number | null;
    avg_economy: number | null;
    /** The last measured tanks, oldest first, ten at most. */
    recent_economy: number[];
    fuel_cost_per_distance: number | null;
    total_cost_per_distance: number | null;
    tracked_distance: number;
    expense_cents: number;
    total_cents: number;
    access: AccessLevel;
    /** When the newest fill-up, service, upgrade or expense took place. */
    last_entry_at: number | null;
  }[];
  months: MonthBucket[];
  /** The line about the tires, for vehicles where it is coming up or due. */
  tire_schedule: Reminder[];
  reminders: Reminder[];
}

export interface ExpenseCategory {
  id: number;
  name: string;
  shared: boolean;
  archived: boolean;
}

export interface Expense extends LoggedBy {
  id: number;
  vehicle_id: number;
  category_id: number;
  category_name: string;
  expense_date: string;
  amount_cents: number;
  odometer: number | null;
  vendor: string | null;
  notes: string | null;
  recurrence_id: number | null;
  recurring: boolean;
}

export interface ExpenseRecurrence {
  id: number;
  vehicle_id: number;
  category_id: number;
  category_name: string;
  amount_cents: number;
  interval_months: 1 | 3 | 6 | 12;
  start_date: string;
  end_date: string | null;
  next_date: string | null;
  vendor: string | null;
  notes: string | null;
}

export interface ExpenseList {
  access: "owner" | "log" | "view";
  expenses: Expense[];
  categories: { id: number; name: string; shared: boolean }[];
  recurrences: ExpenseRecurrence[];
}

export interface ApiKey {
  id: number;
  name: string;
  prefix: string;
  scope: "read" | "write";
  user_id: number;
  username: string;
  expires_at: number;
  created_at: number;
  last_used_at: number | null;
  last_used_ip: string | null;
  revoked_at: number | null;
  assistant: boolean; // works for AI assistants (MCP) only
  key?: string;
}

// --- Reports (internal/app/reports.go, internal/report) ---

export type MetricKind = "distance" | "volume" | "economy" | "money" | "price_per_volume" | "cost_per_distance" | "count";

export interface ReportMetric {
  key: string;
  label: string;
  group: string;
  kind: MetricKind;
  help: string;
  snapshot?: boolean;
}

export type PeriodKind =
  | "previous_week" | "previous_month" | "previous_quarter" | "previous_year"
  | "month_to_date" | "year_to_date" | "last_n_days";
export type Frequency = "none" | "weekly" | "monthly" | "quarterly" | "yearly";
export type RunStatus = "sent" | "failed" | "no_email";

export interface ReportInput {
  name: string;
  metrics: string[];
  vehicle_scope: "all" | "selected";
  vehicle_ids: number[];
  period_kind: PeriodKind;
  period_days: number | null;
  compare_previous: boolean;
  per_vehicle: boolean;
  frequency: Frequency;
  day_of_week: number | null;
  day_of_month: number | null;
  send_hour: number;
  attach_csv: boolean;
  enabled: boolean;
}

export interface Report extends ReportInput {
  id: number;
  next_run_at: number | null;
  last_run_at: number | null;
  last_status: RunStatus | null;
  created_at: number;
  updated_at: number;
}

export interface ReportsResponse {
  reports: Report[];
  catalogue: ReportMetric[];
  groups: string[];
  email_ready: boolean;
  email_note: string;
  timezone: string;
  max_reports: number;
}

export interface ReportSection {
  vehicle_id: number | null;
  name: string;
  values: Record<string, number | null>;
  previous?: Record<string, number | null>;
  estimated?: string[];
  previous_estimated?: string[];
  no_fuel?: boolean;
}

export interface ReportResult {
  name: string;
  period_label: string;
  period_start: string;
  period_end: string;
  previous_label?: string;
  generated_at: number;
  units: { distance: string; volume: string; economy: string; currency: string };
  metrics: ReportMetric[];
  total: ReportSection;
  vehicles: ReportSection[];
  attention: string[];
  vehicle_count: number;
  missing_metrics?: string[];
}

/** A report as its email lays it out (report.View). */
export interface ReportLayout {
  name: string;
  period: string;
  previous: string;
  compare: boolean;
  no_vehicles: boolean;
  nothing_due: boolean;
  tiles: { label: string; value: string; note: string }[][];
  due: { badge: string; text: string; late: boolean }[];
  money: ReportBar[];
  vehicles: ReportBar[];
  charts: { title: string; sparse: boolean; columns: { name: string; label: string; full: string; height: number; current: boolean }[] }[];
  sections: { name: string; rows: { label: string; value: string; previous: string; change: string }[] }[];
  estimate: string;
}

export interface ReportBar {
  label: string;
  value: string;
  sub: string;
  percent: number;
}

export interface ReportRun {
  id: number;
  report_id: number;
  period_start: string;
  period_end: string;
  source: "schedule" | "manual";
  status: RunStatus;
  error: string | null;
  created_at: number;
  result?: ReportResult;
  view?: ReportLayout;
}

export type ConnectedApp = {
  id: number; name: string; host: string; local: boolean; username: string;
  created_at: number; last_used_at: number | null;
};
