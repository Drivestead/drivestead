package app

import (
	"encoding/csv"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/Drivestead/drivestead/internal/backup"
	"github.com/Drivestead/drivestead/internal/db/store"
	"github.com/Drivestead/drivestead/internal/httpx"
)

// csvSafe neutralizes spreadsheet formula injection (OWASP): cells that a
// spreadsheet would treat as a formula are prefixed with a single quote.
// Leading spaces are skipped when checking, because some spreadsheet apps
// trim them before deciding whether a cell is a formula. Full-width sign
// variants (＝＋－＠), which some spreadsheets accept, are caught too.
func csvSafe(s string) string {
	t := strings.TrimLeft(s, " \u00a0")
	if t == "" {
		return s
	}
	if strings.ContainsRune("=+-@\t\r\n|", rune(t[0])) || strings.HasPrefix(t, "＝") ||
		strings.HasPrefix(t, "＋") || strings.HasPrefix(t, "－") || strings.HasPrefix(t, "＠") {
		return "'" + s
	}
	return s
}

func sp(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}

func ip(p *int64) string {
	if p == nil {
		return ""
	}
	return fmtInt(*p)
}

func money(c int64) string { return fmt.Sprintf("%d.%02d", c/100, c%100) }

// handleExportCSV streams one data type as CSV, covering every vehicle the
// caller can reach (their own and any shared with them). Shared data adds
// no new exposure: the same rows are readable through the API. The owner's
// purchase price and date stay out of other people's exports.
func (s *Server) handleExportCSV(w http.ResponseWriter, r *http.Request) {
	kind := r.PathValue("kind")
	userID := uid(r)
	ctx := r.Context()
	avs, err := s.accessibleVehicles(ctx, userID)
	if err != nil {
		s.dbErr(w, r, err)
		return
	}
	vname := map[int64]string{}
	for _, av := range avs {
		vname[av.Vehicle.ID] = vehicleName(av.Vehicle)
	}
	var rows [][]string
	switch kind {
	case "vehicles":
		rows = append(rows, []string{"id", "year", "make", "model", "trim", "vin", "plate", "odometer_unit",
			"purchase_date", "purchase_price", "purchase_odometer", "archived", "notes", "owner", "access"})
		for _, av := range avs {
			v := av.Vehicle
			pp, pd := "", ""
			if av.Level == levelOwner {
				pd = sp(v.PurchaseDate)
				if v.PurchasePriceCents != nil {
					pp = money(*v.PurchasePriceCents)
				}
			}
			rows = append(rows, []string{fmtInt(v.ID), ip(v.Year), v.Make, v.Model, sp(v.Trim), sp(v.Vin), sp(v.Plate),
				v.OdometerUnit, pd, pp, ip(v.PurchaseOdometer), fmt.Sprint(v.ArchivedAt != nil), sp(v.Notes),
				av.OwnerUsername, av.Level.String()})
		}
	case "fuel":
		logs, err := s.db.R.ListAccessibleFuelLogs(ctx, userID)
		if err != nil {
			s.dbErr(w, r, err)
			return
		}
		rows = append(rows, []string{"id", "vehicle_id", "vehicle", "filled_at_utc", "odometer", "trip_distance",
			"volume", "volume_unit", "price_per_unit", "total_cost", "full", "missed_previous", "station", "fuel_grade", "notes", "unusual_tank"})
		for _, l := range logs {
			trip := ""
			if l.TripDistanceTenths != nil {
				trip = fmt.Sprintf("%.1f", float64(*l.TripDistanceTenths)/10)
			}
			rows = append(rows, []string{fmtInt(l.ID), fmtInt(l.VehicleID), vname[l.VehicleID],
				time.Unix(l.FilledAt, 0).UTC().Format(time.RFC3339), ip(l.Odometer), trip,
				fmt.Sprintf("%.3f", float64(l.VolumeMilli)/1000), l.VolumeUnit,
				fmt.Sprintf("%.3f", float64(l.PricePerUnitMills)/1000), money(l.TotalCostCents),
				fmt.Sprint(l.IsFull == 1), fmt.Sprint(l.MissedPrevious == 1), sp(l.Station), sp(l.FuelGrade), sp(l.Notes), fmt.Sprint(l.Unusual == 1)})
		}
	case "service":
		recs, err := s.db.R.ListAccessibleServiceRecords(ctx, userID)
		if err != nil {
			s.dbErr(w, r, err)
			return
		}
		parts, err := s.db.R.ListAccessibleServiceParts(ctx, userID)
		if err != nil {
			s.dbErr(w, r, err)
			return
		}
		pmap := map[int64][]string{}
		for _, p := range parts {
			desc := p.Name
			if p.Brand != nil {
				desc += " (" + *p.Brand + ")"
			}
			if p.PartNumber != nil {
				desc += " #" + *p.PartNumber
			}
			if p.Quantity > 1 {
				desc = fmt.Sprintf("%dx %s", p.Quantity, desc)
			}
			pmap[p.ServiceRecordID] = append(pmap[p.ServiceRecordID], desc)
		}
		rows = append(rows, []string{"id", "vehicle_id", "vehicle", "date", "type", "odometer", "performed_by",
			"shop", "cost", "parts", "notes", "repair"})
		for _, rec := range recs {
			rows = append(rows, []string{fmtInt(rec.ID), fmtInt(rec.VehicleID), vname[rec.VehicleID], rec.ServiceDate,
				rec.TypeName, ip(rec.Odometer), rec.PerformedBy, sp(rec.ShopName), money(rec.CostCents),
				strings.Join(pmap[rec.ID], "; "), sp(rec.Notes), fmt.Sprint(rec.IsRepair == 1)})
		}
	case "upgrades":
		ups, err := s.db.R.ListAccessibleUpgrades(ctx, userID)
		if err != nil {
			s.dbErr(w, r, err)
			return
		}
		rows = append(rows, []string{"id", "vehicle_id", "vehicle", "category", "name", "brand", "part_number",
			"cost", "status", "install_date", "install_odometer", "removed_date", "removed_odometer", "notes"})
		for _, u := range ups {
			c := ""
			if u.CostCents != nil {
				c = money(*u.CostCents)
			}
			rows = append(rows, []string{fmtInt(u.ID), fmtInt(u.VehicleID), vname[u.VehicleID], u.Category, u.Name,
				sp(u.Brand), sp(u.PartNumber), c, u.Status, sp(u.InstallDate), ip(u.InstallOdometer),
				sp(u.RemovedDate), ip(u.RemovedOdometer), sp(u.Notes)})
		}
	case "expenses":
		exps, err := s.db.R.ListAccessibleExpenses(ctx, userID)
		if err != nil {
			s.dbErr(w, r, err)
			return
		}
		rows = append(rows, []string{"id", "vehicle_id", "vehicle", "date", "category", "amount", "odometer",
			"vendor", "recurring", "notes"})
		for _, e := range exps {
			rows = append(rows, []string{fmtInt(e.ID), fmtInt(e.VehicleID), vname[e.VehicleID], e.ExpenseDate,
				e.CategoryName, money(e.AmountCents), ip(e.Odometer), sp(e.Vendor),
				fmt.Sprint(e.OccurrenceDate != nil), sp(e.Notes)})
		}
	case "reminders":
		rems, err := s.db.R.ListAccessibleReminders(ctx, userID)
		if err != nil {
			s.dbErr(w, r, err)
			return
		}
		rows = append(rows, []string{"id", "vehicle_id", "vehicle", "title", "due_mode", "due_odometer", "due_date",
			"interval_distance", "interval_months", "completed", "notes"})
		for _, m := range rems {
			rows = append(rows, []string{fmtInt(m.ID), fmtInt(m.VehicleID), vname[m.VehicleID], m.Title, m.DueMode,
				ip(m.DueOdometer), sp(m.DueDate), ip(m.IntervalDistance), ip(m.IntervalMonths),
				fmt.Sprint(m.CompletedAt != nil), sp(m.Notes)})
		}
	case "warranties":
		list, err := s.db.R.ListAccessibleWarranties(ctx, userID)
		if err != nil {
			s.dbErr(w, r, err)
			return
		}
		rows = append(rows, []string{"id", "vehicle_id", "vehicle", "name", "covers", "record_date", "end_date",
			"end_odometer", "notes"})
		for _, x := range list {
			m := x.Warranty
			covers := x.RecordName
			if m.ServiceRecordID == nil && m.UpgradeID == nil {
				covers = "Whole vehicle"
			}
			rows = append(rows, []string{fmtInt(m.ID), fmtInt(m.VehicleID), vname[m.VehicleID], m.Name, covers,
				x.RecordDate, sp(m.EndDate), ip(m.EndOdometer), sp(m.Notes)})
		}
	case "issues":
		list, err := s.issuesFor(ctx, userID, 0)
		if err != nil {
			s.dbErr(w, r, err)
			return
		}
		rows = append(rows, []string{"id", "vehicle_id", "vehicle", "title", "priority", "noticed_on", "odometer", "status",
			"fixed_on", "fixed_by_service_id", "fixed_by", "notes"})
		for _, x := range list {
			status := "open"
			if x.FixedOn != nil {
				status = "fixed"
			}
			rows = append(rows, []string{fmtInt(x.ID), fmtInt(x.VehicleID), vname[x.VehicleID], x.Title, x.Priority, x.NoticedOn,
				ip(x.Odometer), status, sp(x.FixedOn), ip(x.ServiceRecordID), x.ServiceName, sp(x.Notes)})
		}
	case "tires":
		if rows, err = s.tireRows(ctx, avs); err != nil {
			s.dbErr(w, r, err)
			return
		}
	case "tread":
		if rows, err = s.treadRows(ctx, avs); err != nil {
			s.dbErr(w, r, err)
			return
		}
	default:
		notFound(w)
		return
	}
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="drivestead-%s-%s.csv"`, kind, time.Now().Format("20060102")))
	cw := csv.NewWriter(w)
	for _, row := range rows {
		for i := range row {
			row[i] = csvSafe(row[i])
		}
		_ = cw.Write(row)
	}
	cw.Flush()
}

// handleBackupDownload streams a full backup (admin only: it contains every
// user's data and the secret key).
func (s *Server) handleBackupDownload(w http.ResponseWriter, r *http.Request) {
	if !s.requireStepUp(w, r) {
		return
	}
	rc := http.NewResponseController(w)
	_ = rc.SetWriteDeadline(time.Now().Add(30 * time.Minute))
	actor := principal(r).User
	s.audit(r, &actor.ID, actor.Username, "backup_downloaded", "")
	w.Header().Set("Content-Type", "application/gzip")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="drivestead-backup-%s.tar.gz"`, time.Now().Format("20060102-150405")))
	if err := backup.Write(r.Context(), s.db.Write, s.cfg.DataDir, Version, w); err != nil {
		s.log.Error("backup failed", "err", err)
		// Headers are already sent; abort the stream so the client sees a failure.
		panic(http.ErrAbortHandler)
	}
}

// handleRestoreUpload stages an uploaded backup and restarts the app to
// apply it. The current data is kept in <data>/pre-restore-<timestamp>/.
func (s *Server) handleRestoreUpload(w http.ResponseWriter, r *http.Request) {
	if !s.requireStepUp(w, r) {
		return
	}
	rc := http.NewResponseController(w)
	_ = rc.SetReadDeadline(time.Now().Add(30 * time.Minute))
	r.Body = http.MaxBytesReader(w, r.Body, backup.MaxRestoreBytes)
	ct := r.Header.Get("Content-Type")
	if !strings.HasPrefix(ct, "application/gzip") && !strings.HasPrefix(ct, "application/octet-stream") &&
		!strings.HasPrefix(ct, "application/x-gzip") {
		badRequest(w, "upload the .tar.gz (or encrypted .tar.gz.age) backup file as the request body")
		return
	}
	// Encrypted backups (age) are opened with the passphrase saved in the
	// backup settings. The passphrase is deliberately not accepted in a
	// header: reverse proxies such as Caddy log request headers.
	stored, _ := s.backupPassphrase(r.Context())
	plain, _, err := backup.MaybeDecrypt(r.Body, stored)
	if errors.Is(err, backup.ErrNeedPassphrase) || errors.Is(err, backup.ErrWrongPassphrase) {
		httpx.Error(w, http.StatusUnprocessableEntity, "restore rejected: this backup is encrypted with a passphrase that isn't saved here. "+
			"Save that passphrase in the backup settings and try again, or decrypt the file first with: age -d -o backup.tar.gz FILE.tar.gz.age")
		return
	}
	if err != nil {
		s.backupErr(w, err)
		return
	}
	man, err := backup.Stage(r.Context(), plain, s.cfg.DataDir)
	if err != nil {
		httpx.Error(w, http.StatusUnprocessableEntity, "restore rejected: "+err.Error())
		return
	}
	actor := principal(r).User
	s.audit(r, &actor.ID, actor.Username, "restore_staged", "backup from "+man.CreatedAt)
	s.restartAfterRestore(w, man)
}

// restartAfterRestore answers the client and restarts the app so the staged
// restore is applied before the database is opened again.
func (s *Server) restartAfterRestore(w http.ResponseWriter, man *backup.Manifest) {
	httpx.JSON(w, http.StatusAccepted, map[string]any{
		"status":  "restarting",
		"backup":  man,
		"message": "Backup verified. The app is restarting to apply it. Everyone is signed out; sign in again in a few seconds.",
	})
	if f, ok := w.(http.Flusher); ok {
		f.Flush()
	}
	if s.restartFn != nil {
		go func() {
			time.Sleep(time.Second)
			s.restartFn()
		}()
	}
}

var _ = store.User{}
