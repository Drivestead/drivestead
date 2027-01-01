package app

import (
	"cmp"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/Drivestead/drivestead/internal/brand"
	"github.com/Drivestead/drivestead/internal/db/store"
	"github.com/Drivestead/drivestead/internal/pdf"
)

// The maintenance history PDF is meant to be handed to a buyer. It holds the
// vehicle and the work done on it, and nothing about people: no owner or user
// names, email, plate, purchase details, receipts or documents. Costs, VIN
// and free-text notes are left out unless asked for.

type historyOptions struct {
	Costs, VIN, Notes bool
}

type historyEntry struct {
	date     string
	odometer *int64
	title    string
	who      string
	details  []string
	notes    string
	cost     *int64
}

func (s *Server) handleHistoryPDF(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r, "id")
	if !ok {
		notFound(w)
		return
	}
	acc, ok := s.requireVehicle(w, r, id, levelView)
	if !ok {
		return
	}
	q := r.URL.Query()
	opt := historyOptions{Costs: q.Get("costs") == "1", VIN: q.Get("vin") == "1", Notes: q.Get("notes") == "1"}
	ctx := r.Context()
	u := principal(r).User
	v := acc.Vehicle

	services, err := s.db.R.ListAccessibleServiceRecords(ctx, u.ID)
	if err != nil {
		s.dbErr(w, r, err)
		return
	}
	parts, err := s.db.R.ListAccessibleServiceParts(ctx, u.ID)
	if err != nil {
		s.dbErr(w, r, err)
		return
	}
	upgrades, err := s.db.R.ListAccessibleUpgrades(ctx, u.ID)
	if err != nil {
		s.dbErr(w, r, err)
		return
	}
	logs, err := s.db.R.ListAccessibleFuelLogs(ctx, u.ID)
	if err != nil {
		s.dbErr(w, r, err)
		return
	}

	warranties, err := s.db.R.ListAccessibleWarranties(ctx, u.ID)
	if err != nil {
		s.dbErr(w, r, err)
		return
	}
	// One line per warranty, under the record it covers.
	serviceCover, upgradeCover := map[int64][]string{}, map[int64][]string{}
	var wholeCover []string
	for _, x := range warranties {
		m := x.Warranty
		if m.VehicleID != v.ID {
			continue
		}
		line := "Warranty: " + m.Name + ", until " + warrantyEnd(m.EndDate, m.EndOdometer, v.OdometerUnit)
		switch {
		case m.ServiceRecordID != nil:
			serviceCover[*m.ServiceRecordID] = append(serviceCover[*m.ServiceRecordID], line)
		case m.UpgradeID != nil:
			upgradeCover[*m.UpgradeID] = append(upgradeCover[*m.UpgradeID], line)
		default:
			wholeCover = append(wholeCover, line)
		}
	}

	var odo int64
	see := func(o *int64) {
		if o != nil {
			odo = max(odo, *o)
		}
	}
	for _, l := range logs {
		if l.VehicleID == v.ID {
			see(l.Odometer)
		}
	}
	partsBy := map[int64][]store.ServicePart{}
	for _, p := range parts {
		partsBy[p.ServiceRecordID] = append(partsBy[p.ServiceRecordID], p)
	}
	var entries []historyEntry
	for _, x := range services {
		if x.VehicleID != v.ID {
			continue
		}
		see(x.Odometer)
		e := historyEntry{date: x.ServiceDate, odometer: x.Odometer, title: x.TypeName, who: "Done by owner", notes: sp(x.Notes), cost: &x.CostCents}
		if x.IsRepair == 1 {
			e.title += " (repair)"
		}
		if x.PerformedBy == "shop" {
			e.who = "Done by a shop"
			if n := sp(x.ShopName); n != "" {
				e.who = "Done at " + n
			}
		}
		for _, p := range partsBy[x.ID] {
			line := strings.TrimSpace(strings.Join([]string{sp(p.Brand), p.Name}, " "))
			if n := sp(p.PartNumber); n != "" {
				line += " (part " + n + ")"
			}
			if p.Quantity > 1 {
				line += fmt.Sprintf(" x%d", p.Quantity)
			}
			e.details = append(e.details, line)
		}
		e.details = append(e.details, serviceCover[x.ID]...)
		entries = append(entries, e)
	}
	var mods []historyEntry
	for _, x := range upgrades {
		if x.VehicleID != v.ID || x.Status == "planned" {
			continue
		}
		see(x.InstallOdometer)
		see(x.RemovedOdometer)
		e := historyEntry{date: sp(x.InstallDate), odometer: x.InstallOdometer, notes: sp(x.Notes), cost: x.CostCents,
			title: x.Category + ": " + x.Name, who: "Installed"}
		if x.Status == "removed" {
			e.who = "Installed, later removed"
			if d := sp(x.RemovedDate); d != "" {
				e.who = "Removed " + prettyDate(d)
			}
		}
		if b := strings.TrimSpace(sp(x.Brand) + " " + sp(x.PartNumber)); b != "" {
			e.details = []string{b}
		}
		e.details = append(e.details, upgradeCover[x.ID]...)
		mods = append(mods, e)
	}
	newestFirst := func(a, b historyEntry) int { return cmp.Compare(b.date, a.date) }
	slices.SortStableFunc(entries, newestFirst)
	slices.SortStableFunc(mods, newestFirst)

	name := vehicleName(v)
	if t := sp(v.Trim); t != "" {
		name += " " + t
	}
	today := s.now().In(userLoc(u)).Format("January 2, 2006")

	d := pdf.New()
	d.Footer = oneLine(name) + " - maintenance history"
	d.Text(oneLine(name), pdf.Title)
	d.Text("Maintenance history, prepared "+today, pdf.Small)
	if opt.VIN && sp(v.Vin) != "" {
		d.Text("VIN: "+sp(v.Vin), pdf.Body)
	}
	if odo > 0 {
		d.Text(fmt.Sprintf("Latest recorded odometer: %s %s", thousands(odo), v.OdometerUnit), pdf.Body)
	}
	d.Text("Recorded by the owner in "+brand.Name+". This is not a certified service record.", pdf.Small)

	section := func(title, none string, list []historyEntry) {
		d.Space(10)
		d.Keep(70)
		d.Text(title, pdf.Heading)
		d.Rule()
		if len(list) == 0 {
			d.Text(none, pdf.Body)
			return
		}
		var total int64
		for _, e := range list {
			d.Keep(45)
			right := ""
			if opt.Costs && e.cost != nil {
				right = formatMoney(*e.cost, u.Currency)
				total += *e.cost
			}
			d.Row(oneLine(e.title), right, pdf.Strong)
			meta := []string{}
			if e.date != "" {
				meta = append(meta, prettyDate(e.date))
			}
			if e.odometer != nil {
				meta = append(meta, thousands(*e.odometer)+" "+v.OdometerUnit)
			}
			meta = append(meta, oneLine(e.who))
			d.Text(strings.Join(meta, "  |  "), pdf.Small)
			for _, line := range e.details {
				d.Text(oneLine(line), pdf.Body)
			}
			if opt.Notes && e.notes != "" {
				d.Text(e.notes, pdf.Body)
			}
			d.Space(6)
		}
		if opt.Costs {
			d.Rule()
			d.Row("Total", formatMoney(total, u.Currency), pdf.Strong)
		}
	}
	if len(wholeCover) > 0 {
		d.Space(10)
		d.Keep(70)
		d.Text("Vehicle warranties", pdf.Heading)
		d.Rule()
		for _, line := range wholeCover {
			d.Text(oneLine(line), pdf.Body)
		}
	}
	section("Service", "No service records.", entries)
	if len(mods) > 0 {
		section("Upgrades and modifications", "", mods)
	}

	filename := slug(vehicleName(v)) + "-history.pdf"
	body := d.Bytes()
	w.Header().Set("Content-Type", "application/pdf")
	w.Header().Set("Content-Disposition", `attachment; filename="`+filename+`"`)
	w.Header().Set("Content-Length", strconv.Itoa(len(body)))
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write(body) // #nosec G705 -- a PDF attachment, not HTML
}

func prettyDate(d string) string {
	t, err := time.Parse(time.DateOnly, d)
	if err != nil {
		return d
	}
	return t.Format("Jan 2, 2006")
}

func thousands(n int64) string {
	s := strconv.FormatInt(n, 10)
	for i := len(s) - 3; i > 0; i -= 3 {
		s = s[:i] + "," + s[i:]
	}
	return s
}
