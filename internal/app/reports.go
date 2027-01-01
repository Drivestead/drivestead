package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/Drivestead/drivestead/internal/db/store"
	"github.com/Drivestead/drivestead/internal/httpx"
	"github.com/Drivestead/drivestead/internal/mail"
	"github.com/Drivestead/drivestead/internal/reminders"
	"github.com/Drivestead/drivestead/internal/report"
	"github.com/Drivestead/drivestead/internal/units"
)

const (
	maxReportsPerUser     = 25
	maxReportVehicles     = 200
	keepReportRuns        = 36
	reportSchedulerPeriod = 5 * time.Minute
)

// Run statuses.
const (
	runSent    = "sent"
	runFailed  = "failed"
	runNoEmail = "no_email" // generated and kept in history, but not emailed
)

type reportDTO struct {
	ID              int64    `json:"id"`
	Name            string   `json:"name"`
	Metrics         []string `json:"metrics"`
	VehicleScope    string   `json:"vehicle_scope"`
	VehicleIDs      []int64  `json:"vehicle_ids"`
	PeriodKind      string   `json:"period_kind"`
	PeriodDays      *int64   `json:"period_days"`
	ComparePrevious bool     `json:"compare_previous"`
	PerVehicle      bool     `json:"per_vehicle"`
	Frequency       string   `json:"frequency"`
	DayOfWeek       *int64   `json:"day_of_week"`
	DayOfMonth      *int64   `json:"day_of_month"`
	SendHour        int64    `json:"send_hour"`
	AttachCSV       bool     `json:"attach_csv"`
	Enabled         bool     `json:"enabled"`
	NextRunAt       *int64   `json:"next_run_at"`
	LastRunAt       *int64   `json:"last_run_at"`
	LastStatus      *string  `json:"last_status"`
	CreatedAt       int64    `json:"created_at"`
	UpdatedAt       int64    `json:"updated_at"`
}

func toReportDTO(r store.Report, vehicleIDs []int64, lastStatus *string) reportDTO {
	var metrics []string
	if err := json.Unmarshal([]byte(r.Metrics), &metrics); err != nil || metrics == nil {
		metrics = []string{}
	}
	if vehicleIDs == nil {
		vehicleIDs = []int64{}
	}
	return reportDTO{ID: r.ID, Name: r.Name, Metrics: metrics, VehicleScope: r.VehicleScope, VehicleIDs: vehicleIDs,
		PeriodKind: r.PeriodKind, PeriodDays: r.PeriodDays, ComparePrevious: r.ComparePrevious == 1, PerVehicle: r.PerVehicle == 1,
		Frequency: r.Frequency, DayOfWeek: r.DayOfWeek, DayOfMonth: r.DayOfMonth, SendHour: r.SendHour,
		AttachCSV: r.AttachCsv == 1, Enabled: r.Enabled == 1, NextRunAt: r.NextRunAt, LastRunAt: r.LastRunAt,
		LastStatus: lastStatus, CreatedAt: r.CreatedAt, UpdatedAt: r.UpdatedAt}
}

type reportIn struct {
	Name            string   `json:"name"`
	Metrics         []string `json:"metrics"`
	VehicleScope    string   `json:"vehicle_scope"`
	VehicleIDs      []int64  `json:"vehicle_ids"`
	PeriodKind      string   `json:"period_kind"`
	PeriodDays      *int64   `json:"period_days"`
	ComparePrevious bool     `json:"compare_previous"`
	PerVehicle      bool     `json:"per_vehicle"`
	Frequency       string   `json:"frequency"`
	DayOfWeek       *int64   `json:"day_of_week"`
	DayOfMonth      *int64   `json:"day_of_month"`
	SendHour        int64    `json:"send_hour"`
	AttachCSV       bool     `json:"attach_csv"`
	Enabled         bool     `json:"enabled"`
}

func (in reportIn) definition() report.Definition {
	d := report.Definition{Name: in.Name, Metrics: in.Metrics, PeriodKind: in.PeriodKind,
		ComparePrevious: in.ComparePrevious, PerVehicle: in.PerVehicle}
	if in.PeriodDays != nil {
		d.PeriodDays = int(*in.PeriodDays)
	}
	return d
}

func (in reportIn) schedule() report.Schedule {
	s := report.Schedule{Frequency: in.Frequency, Hour: int(in.SendHour)}
	if in.DayOfWeek != nil {
		s.DayOfWeek = int(*in.DayOfWeek)
	}
	if in.DayOfMonth != nil {
		s.DayOfMonth = int(*in.DayOfMonth)
	}
	return s
}

func scheduleOf(r store.Report) report.Schedule {
	s := report.Schedule{Frequency: r.Frequency, Hour: int(r.SendHour)}
	if r.DayOfWeek != nil {
		s.DayOfWeek = int(*r.DayOfWeek)
	}
	if r.DayOfMonth != nil {
		s.DayOfMonth = int(*r.DayOfMonth)
	}
	return s
}

func definitionOf(r store.Report) report.Definition {
	d := report.Definition{Name: r.Name, PeriodKind: r.PeriodKind, ComparePrevious: r.ComparePrevious == 1, PerVehicle: r.PerVehicle == 1}
	_ = json.Unmarshal([]byte(r.Metrics), &d.Metrics)
	if r.PeriodDays != nil {
		d.PeriodDays = int(*r.PeriodDays)
	}
	return d
}

func userLoc(u store.User) *time.Location {
	loc, err := time.LoadLocation(u.Timezone)
	if err != nil {
		return time.UTC
	}
	return loc
}

// reportCategories are the user's own expense categories.
func (s *Server) reportCategories(ctx context.Context, userID int64) ([]report.Category, error) {
	rows, err := s.db.R.ListExpenseCategories(ctx, userID)
	if err != nil {
		return nil, err
	}
	out := make([]report.Category, 0, len(rows))
	for _, c := range rows {
		name := c.Name
		if c.ArchivedAt != nil {
			name += " (hidden)"
		}
		out = append(out, report.Category{ID: c.ID, Name: name})
	}
	return out, nil
}

// reportExpenses returns the other expenses the user may see (everything on
// their own vehicles, shared categories only on vehicles shared with them).
// A shared vehicle's owner has their own category rows, so those are matched
// to the user's category of the same name: "Tolls" covers shared cars too.
func (s *Server) reportExpenses(ctx context.Context, userID int64) ([]report.Expense, error) {
	cats, err := s.db.R.ListExpenseCategories(ctx, userID)
	if err != nil {
		return nil, err
	}
	mine := make(map[string]int64, len(cats))
	for _, c := range cats {
		mine[strings.ToLower(c.Name)] = c.ID
	}
	rows, err := s.db.R.ListAccessibleExpenses(ctx, userID)
	if err != nil {
		return nil, err
	}
	out := make([]report.Expense, 0, len(rows))
	for _, e := range rows {
		cat := e.CategoryID
		if e.UserID != userID {
			cat = mine[strings.ToLower(e.CategoryName)] // 0: counts in the total only
		}
		out = append(out, report.Expense{VehicleID: e.VehicleID, Date: e.ExpenseDate, CategoryID: cat,
			AmountCents: e.AmountCents, Odometer: e.Odometer})
	}
	return out, nil
}

// reportCatalogue is the metric catalogue for one user.
func (s *Server) reportCatalogue(ctx context.Context, userID int64) ([]report.Metric, error) {
	cats, err := s.reportCategories(ctx, userID)
	if err != nil {
		return nil, err
	}
	return report.Catalogue(cats), nil
}

// validateReport normalises and checks input. Vehicles must belong to the user.
func (s *Server) validateReport(ctx context.Context, userID int64, in *reportIn) (validator, error) {
	v := validator{}
	in.Name = v.reqText("name", in.Name, 120)
	cat, err := s.reportCatalogue(ctx, userID)
	if err != nil {
		return nil, err
	}
	idx := report.Index(cat)
	seen := map[string]bool{}
	var metrics []string
	for _, k := range in.Metrics {
		if seen[k] {
			continue
		}
		seen[k] = true
		if _, ok := idx[k]; !ok {
			v["metrics"] = "unknown metric"
			break
		}
		metrics = append(metrics, k)
	}
	in.Metrics = metrics
	switch {
	case len(in.Metrics) == 0 && v["metrics"] == "":
		v["metrics"] = "pick at least one metric"
	case len(in.Metrics) > report.MaxMetrics:
		v["metrics"] = fmt.Sprintf("pick at most %d metrics", report.MaxMetrics)
	}

	v.oneOf("vehicle_scope", in.VehicleScope, "all", "selected")
	if in.VehicleScope == "selected" {
		ids := map[int64]bool{}
		var clean []int64
		for _, id := range in.VehicleIDs {
			if !ids[id] {
				ids[id] = true
				clean = append(clean, id)
			}
		}
		in.VehicleIDs = clean
		switch {
		case len(clean) == 0:
			v["vehicle_ids"] = "pick at least one vehicle"
		case len(clean) > maxReportVehicles:
			v["vehicle_ids"] = "too many vehicles"
		default:
			owned, err := s.reportVisibleVehicles(ctx, userID)
			if err != nil {
				return nil, err
			}
			for _, id := range clean {
				if _, ok := owned[id]; !ok {
					v["vehicle_ids"] = "unknown vehicle"
					break
				}
			}
		}
	} else {
		in.VehicleIDs = nil
	}

	v.oneOf("period_kind", in.PeriodKind, report.PeriodKinds...)
	if in.PeriodKind == report.PeriodLastNDays {
		if in.PeriodDays == nil {
			v["period_days"] = "required for this period"
		}
		v.intRange("period_days", in.PeriodDays, 1, report.MaxPeriodDays)
	} else {
		in.PeriodDays = nil
	}

	v.oneOf("frequency", in.Frequency, report.Frequencies...)
	v.intRange("send_hour", &in.SendHour, 0, 23)
	switch in.Frequency {
	case report.FreqWeekly:
		if in.DayOfWeek == nil {
			v["day_of_week"] = "required for weekly reports"
		}
		v.intRange("day_of_week", in.DayOfWeek, 0, 6)
		in.DayOfMonth = nil
	case report.FreqMonthly, report.FreqQuarterly, report.FreqYearly:
		if in.DayOfMonth == nil {
			v["day_of_month"] = "required for this schedule"
		}
		v.intRange("day_of_month", in.DayOfMonth, 0, 28)
		in.DayOfWeek = nil
	default:
		in.DayOfWeek, in.DayOfMonth = nil, nil
	}
	return v, nil
}

// reportVisibleVehicles returns the vehicles the user can currently access:
// their own and any shared with them.
func (s *Server) reportVisibleVehicles(ctx context.Context, userID int64) (map[int64]accessibleVehicle, error) {
	rows, err := s.accessibleVehicles(ctx, userID)
	if err != nil {
		return nil, err
	}
	out := make(map[int64]accessibleVehicle, len(rows))
	for _, v := range rows {
		out[v.Vehicle.ID] = v
	}
	return out, nil
}

// runVisible reports whether a stored report may still be shown: every
// vehicle in it that belonged to someone else must still be shared.
func runVisible(resultJSON string, visible map[int64]accessibleVehicle) bool {
	var r struct {
		Shared []int64 `json:"shared_vehicle_ids"`
	}
	if err := json.Unmarshal([]byte(resultJSON), &r); err != nil {
		return false
	}
	for _, id := range r.Shared {
		if _, ok := visible[id]; !ok {
			return false
		}
	}
	return true
}

// keepVisible drops vehicle IDs the user can no longer access.
func keepVisible(ids []int64, visible map[int64]accessibleVehicle) []int64 {
	out := []int64{}
	for _, id := range ids {
		if _, ok := visible[id]; ok {
			out = append(out, id)
		}
	}
	return out
}

// nextRun computes when a report should next be sent, or nil.
func (s *Server) nextRun(u store.User, enabled bool, sched report.Schedule) *int64 {
	if !enabled {
		return nil
	}
	t, ok := sched.Next(s.now(), userLoc(u))
	if !ok {
		return nil
	}
	return ptrI(t.Unix())
}

func metricsJSON(m []string) string {
	b, _ := json.Marshal(m)
	return string(b)
}

// --- loading data ---

// reportInput loads the records a report reads, for the given scope.
func (s *Server) reportInput(ctx context.Context, u store.User, scope string, selected []int64) (report.Input, error) {
	loc := userLoc(u)
	in := report.Input{Units: report.Units{Distance: u.DistanceUnit, Volume: u.VolumeUnit, Economy: u.EconomyUnit, Currency: u.Currency}}
	visible, err := s.reportVisibleVehicles(ctx, u.ID)
	if err != nil {
		return in, err
	}
	inScope := map[int64]bool{}
	if scope == "selected" {
		for _, id := range selected {
			if _, ok := visible[id]; ok {
				inScope[id] = true
			}
		}
	} else {
		for id := range visible {
			inScope[id] = true
		}
	}
	all, err := s.accessibleVehicles(ctx, u.ID) // stable display order
	if err != nil {
		return in, err
	}
	levels := map[int64]accessLevel{}
	for _, av := range all {
		v := av.Vehicle
		if !inScope[v.ID] {
			continue
		}
		levels[v.ID] = av.Level
		name, shared := vehicleName(v), av.Level != levelOwner
		if shared {
			name += " (shared by " + av.OwnerUsername + ")"
		}
		in.Vehicles = append(in.Vehicles, report.Vehicle{ID: v.ID, Name: name, OdometerUnit: v.OdometerUnit, Archived: v.ArchivedAt != nil, Shared: shared})
	}

	logs, err := s.db.R.ListAccessibleFuelLogs(ctx, u.ID)
	if err != nil {
		return in, err
	}
	for _, l := range logs {
		if !inScope[l.VehicleID] {
			continue
		}
		f := report.Fill{ID: l.ID, VehicleID: l.VehicleID, At: time.Unix(l.FilledAt, 0).In(loc), Odometer: l.Odometer,
			Liters: units.MilliToLiters(l.VolumeMilli, l.VolumeUnit), CostCents: l.TotalCostCents,
			IsFull: l.IsFull == 1, MissedPrevious: l.MissedPrevious == 1}
		if l.TripDistanceTenths != nil {
			t := float64(*l.TripDistanceTenths) / 10
			f.TripDistance = &t
		}
		in.Fills = append(in.Fills, f)
	}
	svcs, err := s.db.R.ListAccessibleServiceRecords(ctx, u.ID)
	if err != nil {
		return in, err
	}
	for _, sv := range svcs {
		if inScope[sv.VehicleID] {
			in.Services = append(in.Services, report.Service{VehicleID: sv.VehicleID, Date: sv.ServiceDate, Odometer: sv.Odometer, CostCents: sv.CostCents, Repair: sv.IsRepair == 1})
		}
	}
	upgs, err := s.db.R.ListAccessibleUpgrades(ctx, u.ID)
	if err != nil {
		return in, err
	}
	for _, ug := range upgs {
		if !inScope[ug.VehicleID] || ug.Status == "planned" || ug.CostCents == nil {
			continue
		}
		d := time.Unix(ug.CreatedAt, 0).In(loc).Format(time.DateOnly)
		if ug.InstallDate != nil {
			d = *ug.InstallDate
		}
		in.Upgrades = append(in.Upgrades, report.Upgrade{VehicleID: ug.VehicleID, Date: d, CostCents: *ug.CostCents})
	}
	exp, err := s.reportExpenses(ctx, u.ID)
	if err != nil {
		return in, err
	}
	for _, e := range exp {
		if inScope[e.VehicleID] {
			in.Expenses = append(in.Expenses, e)
		}
	}
	if in.Catalogue, err = s.reportCatalogue(ctx, u.ID); err != nil {
		return in, err
	}

	rems, err := s.db.R.ListAccessibleReminders(ctx, u.ID)
	if err != nil {
		return in, err
	}
	var open []store.Reminder
	for _, rm := range rems {
		if rm.CompletedAt == nil && inScope[rm.VehicleID] {
			open = append(open, rm)
		}
	}
	evaluated, err := s.evaluateReminders(ctx, u, open, levels)
	if err != nil {
		return in, err
	}
	schedule, err := s.tireSchedule(ctx, u, 0)
	if err != nil {
		return in, err
	}
	for _, e := range schedule {
		if inScope[e.VehicleID] {
			evaluated = append(evaluated, e.reminderDTO)
		}
	}
	sortReminders(evaluated)
	for _, d := range evaluated {
		if d.Status != reminders.StatusOK {
			in.Attention = append(in.Attention, report.Attention{VehicleID: d.VehicleID, Line: strings.TrimPrefix(describeReminder(d, u), "- ")})
		}
	}
	return in, nil
}

// computeReport generates a saved report as of "at".
func (s *Server) computeReport(ctx context.Context, u store.User, r store.Report, at time.Time) (report.Result, error) {
	var ids []int64
	if r.VehicleScope == "selected" {
		var err error
		if ids, err = s.db.R.ListReportVehicleIDs(ctx, r.ID); err != nil {
			return report.Result{}, err
		}
	}
	in, err := s.reportInput(ctx, u, r.VehicleScope, ids)
	if err != nil {
		return report.Result{}, err
	}
	return report.Compute(definitionOf(r), in, at.In(userLoc(u)))
}

// --- running and delivery ---

// reportEmailReady reports whether a report can be emailed to the user, and
// if not, why. Reports go only to the owner's own verified address.
func (s *Server) reportEmailReady(ctx context.Context, u store.User) (bool, string) {
	switch {
	case !s.emailConfigured(ctx):
		return false, "Email is not set up on this server (an admin configures SMTP)."
	case u.Email == nil || *u.Email == "":
		return false, "Add an email address in Settings to receive reports."
	case u.EmailVerifiedAt == nil:
		return false, "Verify your email address in Settings to receive reports."
	}
	return true, ""
}

func (s *Server) appURL(path string) string {
	return strings.TrimRight(s.cfg.BaseURL.String(), "/") + "/" + path
}

// runReport generates a report, stores it in history and emails it when
// possible. It returns the stored run.
func (s *Server) runReport(ctx context.Context, u store.User, r store.Report, at time.Time, source string) (store.ReportRun, error) {
	res, err := s.computeReport(ctx, u, r, at)
	if err != nil {
		return store.ReportRun{}, err
	}
	resJSON, err := json.Marshal(res)
	if err != nil {
		return store.ReportRun{}, err
	}
	status, errText := runNoEmail, ""
	if ok, why := s.reportEmailReady(ctx, u); !ok {
		errText = why
	} else if err := s.sendReport(ctx, u, r, res); err != nil {
		status, errText = runFailed, truncate(err.Error(), 300)
		s.log.Error("report email failed", "user_id", u.ID, "report_id", r.ID, "err", err)
	} else {
		status = runSent
		s.log.Info("report email sent", "user_id", u.ID, "report_id", r.ID, "source", source)
	}
	run := store.CreateReportRunParams{ReportID: r.ID, UserID: u.ID, PeriodStart: res.PeriodStart, PeriodEnd: res.PeriodEnd,
		Source: source, Status: status, ResultJson: string(resJSON), Error: strPtrOrNil(errText), Now: s.unix()}
	id, err := s.db.W.CreateReportRun(ctx, run)
	if err != nil {
		return store.ReportRun{}, err
	}
	if err := s.db.W.PruneReportRuns(ctx, store.PruneReportRunsParams{ReportID: r.ID, Keep: keepReportRuns}); err != nil {
		s.log.Error("prune report runs", "report_id", r.ID, "err", err)
	}
	return store.ReportRun{ID: id, ReportID: r.ID, UserID: u.ID, PeriodStart: run.PeriodStart, PeriodEnd: run.PeriodEnd,
		Source: source, Status: status, ResultJson: run.ResultJson, Error: run.Error, CreatedAt: run.Now}, nil
}

func (s *Server) sendReport(ctx context.Context, u store.User, r store.Report, res report.Result) error {
	link := s.appURL("reports")
	html, err := res.HTML(link)
	if err != nil {
		return err
	}
	msg := mail.Message{To: *u.Email, Subject: strings.NewReplacer("\r", " ", "\n", " ").Replace(res.Subject()),
		Body: res.Text(link), HTML: html}
	if r.AttachCsv == 1 {
		data, err := res.CSV()
		if err != nil {
			return err
		}
		msg.Attachments = []mail.Attachment{{Filename: reportFilename(res), ContentType: "text/csv; charset=utf-8", Data: data}}
	}
	ms, err := s.smtpSettings(ctx)
	if err != nil {
		return err
	}
	return s.mail.Send(ctx, ms, msg)
}

func reportFilename(res report.Result) string {
	return mail.SafeFilename(res.Name) + "_" + res.PeriodStart + "_" + res.PeriodEnd + ".csv"
}

// runScheduledReports sends every report whose time has come. A report that
// was due several times while the app was down is sent once, for the most
// recent of those periods. next_run_at is moved forward before the report is
// generated (at-most-once), so a crash mid-send never causes a duplicate.
func (s *Server) runScheduledReports(ctx context.Context) {
	now := s.now()
	due, err := s.db.R.ListDueReports(ctx, ptrI(now.Unix()))
	if err != nil {
		s.log.Error("scheduled reports: list", "err", err)
		return
	}
	for _, r := range due {
		if ctx.Err() != nil {
			return
		}
		u, err := s.db.R.GetUserByID(ctx, r.UserID)
		if err != nil {
			continue
		}
		loc := userLoc(u)
		sched := scheduleOf(r)
		scheduledFor := sched.LatestDue(time.Unix(*r.NextRunAt, 0), now, loc)
		var next *int64
		if t, ok := sched.Next(now, loc); ok {
			next = ptrI(t.Unix())
		}
		n, err := s.db.W.ClaimReportRun(ctx, store.ClaimReportRunParams{NewNextRunAt: next, Now: ptrI(now.Unix()), ID: r.ID, OldNextRunAt: r.NextRunAt})
		if err != nil || n == 0 {
			continue // changed or claimed meanwhile
		}
		if u.DisabledAt != nil {
			continue
		}
		if _, err := s.runReport(ctx, u, r, scheduledFor, "schedule"); err != nil {
			s.log.Error("scheduled report failed", "user_id", u.ID, "report_id", r.ID, "err", err)
		}
	}
}

// rescheduleUserReports recomputes next send times, e.g. after the user
// changes time zone.
func (s *Server) rescheduleUserReports(ctx context.Context, u store.User) {
	rows, err := s.db.R.ListReports(ctx, u.ID)
	if err != nil {
		s.log.Error("reschedule reports", "user_id", u.ID, "err", err)
		return
	}
	for _, r := range rows {
		next := s.nextRun(u, r.Enabled == 1, scheduleOf(r))
		if err := s.db.W.SetReportNextRun(ctx, store.SetReportNextRunParams{NextRunAt: next, ID: r.ID, UserID: u.ID}); err != nil {
			s.log.Error("reschedule report", "report_id", r.ID, "err", err)
		}
	}
}

// --- handlers ---

func (s *Server) handleListReports(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	u := principal(r).User
	rows, err := s.db.R.ListReports(ctx, u.ID)
	if err != nil {
		s.dbErr(w, r, err)
		return
	}
	links, err := s.db.R.ListUserReportVehicles(ctx, u.ID)
	if err != nil {
		s.dbErr(w, r, err)
		return
	}
	visible, err := s.reportVisibleVehicles(ctx, u.ID)
	if err != nil {
		s.dbErr(w, r, err)
		return
	}
	byReport := map[int64][]int64{}
	for _, l := range links {
		if _, ok := visible[l.VehicleID]; !ok {
			continue
		}
		byReport[l.ReportID] = append(byReport[l.ReportID], l.VehicleID)
	}
	last, err := s.db.R.LastReportRunStatuses(ctx, u.ID)
	if err != nil {
		s.dbErr(w, r, err)
		return
	}
	status := map[int64]string{}
	for _, l := range last {
		status[l.ReportID] = l.Status
	}
	cat, err := s.reportCatalogue(ctx, u.ID)
	if err != nil {
		s.dbErr(w, r, err)
		return
	}
	out := make([]reportDTO, 0, len(rows))
	for _, rep := range rows {
		var st *string
		if v, ok := status[rep.ID]; ok {
			st = &v
		}
		out = append(out, toReportDTO(rep, byReport[rep.ID], st))
	}
	ready, why := s.reportEmailReady(ctx, u)
	httpx.JSON(w, http.StatusOK, map[string]any{
		"reports":     out,
		"catalogue":   cat,
		"groups":      report.Groups,
		"email_ready": ready,
		"email_note":  why,
		"timezone":    u.Timezone,
		"max_reports": maxReportsPerUser,
	})
}

func (s *Server) getReportDTO(ctx context.Context, userID, id int64) (reportDTO, store.Report, error) {
	rep, err := s.db.R.GetReport(ctx, store.GetReportParams{ID: id, UserID: userID})
	if err != nil {
		return reportDTO{}, rep, err
	}
	ids, err := s.db.R.ListReportVehicleIDs(ctx, id)
	if err != nil {
		return reportDTO{}, rep, err
	}
	visible, err := s.reportVisibleVehicles(ctx, userID)
	if err != nil {
		return reportDTO{}, rep, err
	}
	return toReportDTO(rep, keepVisible(ids, visible), nil), rep, nil
}

func (s *Server) handleGetReport(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r, "id")
	if !ok {
		notFound(w)
		return
	}
	dto, _, err := s.getReportDTO(r.Context(), uid(r), id)
	if err != nil {
		s.dbErr(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusOK, dto)
}

func (s *Server) decodeReport(w http.ResponseWriter, r *http.Request) (reportIn, bool) {
	var in reportIn
	if err := httpx.Decode(w, r, &in); err != nil {
		badRequest(w, err.Error())
		return in, false
	}
	v, err := s.validateReport(r.Context(), uid(r), &in)
	if err != nil {
		s.dbErr(w, r, err)
		return in, false
	}
	if !v.ok() {
		httpx.FieldErrors(w, v)
		return in, false
	}
	return in, true
}

func (s *Server) saveReportVehicles(q *store.Queries, ctx context.Context, reportID int64, ids []int64) error {
	if err := q.ClearReportVehicles(ctx, reportID); err != nil {
		return err
	}
	for _, vid := range ids {
		if err := q.AddReportVehicle(ctx, store.AddReportVehicleParams{ReportID: reportID, VehicleID: vid}); err != nil {
			return err
		}
	}
	return nil
}

func (s *Server) handleCreateReport(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	u := principal(r).User
	in, ok := s.decodeReport(w, r)
	if !ok {
		return
	}
	var id int64
	err := s.db.Tx(ctx, func(q *store.Queries) error {
		n, err := q.CountReports(ctx, u.ID)
		if err != nil {
			return err
		}
		if n >= maxReportsPerUser {
			return errTooManyReports
		}
		rep, err := q.CreateReport(ctx, store.CreateReportParams{
			UserID: u.ID, Name: in.Name, Metrics: metricsJSON(in.Metrics), VehicleScope: in.VehicleScope,
			PeriodKind: in.PeriodKind, PeriodDays: in.PeriodDays, ComparePrevious: b2i(in.ComparePrevious), PerVehicle: b2i(in.PerVehicle),
			Frequency: in.Frequency, DayOfWeek: in.DayOfWeek, DayOfMonth: in.DayOfMonth, SendHour: in.SendHour,
			AttachCsv: b2i(in.AttachCSV), Enabled: b2i(in.Enabled), NextRunAt: s.nextRun(u, in.Enabled, in.schedule()), Now: s.unix(),
		})
		if err != nil {
			return err
		}
		id = rep.ID
		return s.saveReportVehicles(q, ctx, rep.ID, in.VehicleIDs)
	})
	if errors.Is(err, errTooManyReports) {
		httpx.Error(w, http.StatusConflict, fmt.Sprintf("you can have up to %d reports", maxReportsPerUser))
		return
	}
	if err != nil {
		s.dbErr(w, r, err)
		return
	}
	s.activity(r, nil, "report.create", "report %d (%s)", id, in.Name)
	dto, _, err := s.getReportDTO(ctx, u.ID, id)
	if err != nil {
		s.dbErr(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusCreated, dto)
}

var errTooManyReports = errors.New("too many reports")

func (s *Server) handleUpdateReport(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r, "id")
	if !ok {
		notFound(w)
		return
	}
	ctx := r.Context()
	u := principal(r).User
	if _, err := s.db.R.GetReport(ctx, store.GetReportParams{ID: id, UserID: u.ID}); err != nil {
		s.dbErr(w, r, err)
		return
	}
	in, ok := s.decodeReport(w, r)
	if !ok {
		return
	}
	err := s.db.Tx(ctx, func(q *store.Queries) error {
		if _, err := q.UpdateReport(ctx, store.UpdateReportParams{
			Name: in.Name, Metrics: metricsJSON(in.Metrics), VehicleScope: in.VehicleScope,
			PeriodKind: in.PeriodKind, PeriodDays: in.PeriodDays, ComparePrevious: b2i(in.ComparePrevious), PerVehicle: b2i(in.PerVehicle),
			Frequency: in.Frequency, DayOfWeek: in.DayOfWeek, DayOfMonth: in.DayOfMonth, SendHour: in.SendHour,
			AttachCsv: b2i(in.AttachCSV), Enabled: b2i(in.Enabled), NextRunAt: s.nextRun(u, in.Enabled, in.schedule()),
			Now: s.unix(), ID: id, UserID: u.ID,
		}); err != nil {
			return err
		}
		return s.saveReportVehicles(q, ctx, id, in.VehicleIDs)
	})
	if err != nil {
		s.dbErr(w, r, err)
		return
	}
	s.activity(r, nil, "report.update", "report %d (%s)", id, in.Name)
	dto, _, err := s.getReportDTO(ctx, u.ID, id)
	if err != nil {
		s.dbErr(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusOK, dto)
}

func (s *Server) handleDeleteReport(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r, "id")
	if !ok {
		notFound(w)
		return
	}
	name := s.nameOf(r, "SELECT name FROM reports WHERE id = ? AND user_id = ?", id, uid(r))
	n, err := s.db.W.DeleteReport(r.Context(), store.DeleteReportParams{ID: id, UserID: uid(r)})
	if err != nil {
		s.dbErr(w, r, err)
		return
	}
	if n == 0 {
		notFound(w)
		return
	}
	s.activity(r, nil, "report.delete", "report %d (%s)", id, name)
	w.WriteHeader(http.StatusNoContent)
}

// handlePreviewReport computes an unsaved report definition, for the live
// preview in the report builder. Nothing is stored or sent.
func (s *Server) handlePreviewReport(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	u := principal(r).User
	in, ok := s.decodeReport(w, r)
	if !ok {
		return
	}
	data, err := s.reportInput(ctx, u, in.VehicleScope, in.VehicleIDs)
	if err != nil {
		s.dbErr(w, r, err)
		return
	}
	res, err := report.Compute(in.definition(), data, s.now().In(userLoc(u)))
	if err != nil {
		badRequest(w, err.Error())
		return
	}
	httpx.JSON(w, http.StatusOK, struct {
		report.Result
		View report.View `json:"view"`
	}{res, res.View("")})
}

// handleSendReport generates a report now and emails it (if email is set up).
func (s *Server) handleSendReport(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r, "id")
	if !ok {
		notFound(w)
		return
	}
	ctx := r.Context()
	u := principal(r).User
	rep, err := s.db.R.GetReport(ctx, store.GetReportParams{ID: id, UserID: u.ID})
	if err != nil {
		s.dbErr(w, r, err)
		return
	}
	if !s.sensitiveLimiter.Allow(fmt.Sprint("report-send:", u.ID)) {
		httpx.Error(w, http.StatusTooManyRequests, "too many reports sent; try again in a few minutes")
		return
	}
	run, err := s.runReport(context.WithoutCancel(ctx), u, rep, s.now(), "manual")
	if err != nil {
		s.dbErr(w, r, err)
		return
	}
	_ = s.db.W.SetReportLastRun(ctx, store.SetReportLastRunParams{Now: ptrI(s.unix()), ID: id, UserID: u.ID})
	httpx.JSON(w, http.StatusOK, toRunDTO(run))
}

type runDTO struct {
	ID          int64           `json:"id"`
	ReportID    int64           `json:"report_id"`
	PeriodStart string          `json:"period_start"`
	PeriodEnd   string          `json:"period_end"`
	Source      string          `json:"source"`
	Status      string          `json:"status"`
	Error       *string         `json:"error"`
	CreatedAt   int64           `json:"created_at"`
	Result      json.RawMessage `json:"result,omitempty"`
	View        *report.View    `json:"view,omitempty"` // as the email lays it out
}

func toRunDTO(r store.ReportRun) runDTO {
	return runDTO{ID: r.ID, ReportID: r.ReportID, PeriodStart: r.PeriodStart, PeriodEnd: r.PeriodEnd, Source: r.Source,
		Status: r.Status, Error: r.Error, CreatedAt: r.CreatedAt}
}

func (s *Server) handleListReportRuns(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r, "id")
	if !ok {
		notFound(w)
		return
	}
	ctx := r.Context()
	userID := uid(r)
	if _, err := s.db.R.GetReport(ctx, store.GetReportParams{ID: id, UserID: userID}); err != nil {
		s.dbErr(w, r, err)
		return
	}
	rows, err := s.db.R.ListReportRuns(ctx, store.ListReportRunsParams{ReportID: id, UserID: userID})
	if err != nil {
		s.dbErr(w, r, err)
		return
	}
	visible, err := s.reportVisibleVehicles(ctx, userID)
	if err != nil {
		s.dbErr(w, r, err)
		return
	}
	out := make([]runDTO, 0, len(rows))
	for _, x := range rows {
		if !runVisible(x.ResultJson, visible) {
			continue
		}
		out = append(out, runDTO{ID: x.ID, ReportID: x.ReportID, PeriodStart: x.PeriodStart, PeriodEnd: x.PeriodEnd,
			Source: x.Source, Status: x.Status, Error: x.Error, CreatedAt: x.CreatedAt})
	}
	httpx.JSON(w, http.StatusOK, out)
}

func (s *Server) getRun(w http.ResponseWriter, r *http.Request) (store.ReportRun, bool) {
	id, ok := pathID(r, "id")
	if !ok {
		notFound(w)
		return store.ReportRun{}, false
	}
	run, err := s.db.R.GetReportRun(r.Context(), store.GetReportRunParams{ID: id, UserID: uid(r)})
	if err != nil {
		s.dbErr(w, r, err)
		return run, false
	}
	visible, err := s.reportVisibleVehicles(r.Context(), uid(r))
	if err != nil {
		s.dbErr(w, r, err)
		return run, false
	}
	if !runVisible(run.ResultJson, visible) {
		notFound(w)
		return run, false
	}
	return run, true
}

func (s *Server) handleGetReportRun(w http.ResponseWriter, r *http.Request) {
	run, ok := s.getRun(w, r)
	if !ok {
		return
	}
	dto := toRunDTO(run)
	dto.Result = json.RawMessage(run.ResultJson)
	var res report.Result
	if err := json.Unmarshal([]byte(run.ResultJson), &res); err != nil {
		s.dbErr(w, r, err)
		return
	}
	view := res.View("")
	dto.View = &view
	httpx.JSON(w, http.StatusOK, dto)
}

func (s *Server) handleReportRunCSV(w http.ResponseWriter, r *http.Request) {
	run, ok := s.getRun(w, r)
	if !ok {
		return
	}
	var res report.Result
	if err := json.Unmarshal([]byte(run.ResultJson), &res); err != nil {
		s.dbErr(w, r, err)
		return
	}
	data, err := res.CSV()
	if err != nil {
		s.dbErr(w, r, err)
		return
	}
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="`+reportFilename(res)+`"`)
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write(data)
}
