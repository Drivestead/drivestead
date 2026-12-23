package app

import (
	"encoding/csv"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/Drivestead/drivestead/internal/db/store"
	"github.com/Drivestead/drivestead/internal/httpx"
)

// The admin's view of the audit table: filtered pages and a CSV export.

const (
	auditPageSize    = 100
	auditExportBatch = 1000
)

type auditEventDTO struct {
	ID          int64   `json:"id"`
	UserID      *int64  `json:"user_id"`
	Username    *string `json:"username"`
	Attempted   *string `json:"username_attempted"`
	Event       string  `json:"event"`
	Detail      *string `json:"detail"`
	IP          *string `json:"ip"`
	UserAgent   *string `json:"user_agent"`
	VehicleName *string `json:"vehicle_name"`
	CreatedAt   int64   `json:"created_at"`
}

// isActivity mirrors the category test in ListAuditEvents.
func isActivity(event string) bool {
	return strings.Contains(event, ".") || event == "import_committed" || event == "import_undone"
}

// auditFilter reads the filters shared by the page and the export:
// category (security, activity or empty for both), user and vehicle
// ("id:<n>", or "name:<text>" for a deleted one) and q, free text.
func auditFilter(r *http.Request) (store.ListAuditEventsParams, bool) {
	var f store.ListAuditEventsParams
	query := r.URL.Query()
	switch c := query.Get("category"); c {
	case "", "security", "activity":
		f.Category = c
	default:
		return f, false
	}
	pick := func(value string, id *int64, name *string) bool {
		if value == "" {
			return true
		}
		kind, rest, _ := strings.Cut(value, ":")
		if rest == "" {
			return false
		}
		switch kind {
		case "id":
			n, err := strconv.ParseInt(rest, 10, 64)
			*id = n
			return err == nil && n > 0
		case "name":
			*name = rest
			return true
		}
		return false
	}
	f.Search = truncate(strings.TrimSpace(query.Get("q")), 100)
	ok := pick(query.Get("user"), &f.ByUserID, &f.ByUserName) &&
		pick(query.Get("vehicle"), &f.ByVehicleID, &f.ByVehicleName)
	return f, ok
}

func toAuditEventDTO(e store.ListAuditEventsRow) auditEventDTO {
	return auditEventDTO{e.ID, e.UserID, e.Username, e.UsernameAttempted, e.Event, e.Detail, e.Ip, e.UserAgent,
		e.VehicleName, e.CreatedAt}
}

// handleAuditLog returns one page, newest first. next_before is the value
// of "before" for the following page, or null on the last one.
func (s *Server) handleAuditLog(w http.ResponseWriter, r *http.Request) {
	f, ok := auditFilter(r)
	if !ok {
		badRequest(w, "invalid filter")
		return
	}
	if v := r.URL.Query().Get("before"); v != "" {
		n, err := strconv.ParseInt(v, 10, 64)
		if err != nil || n <= 0 {
			badRequest(w, "invalid before")
			return
		}
		f.BeforeID = n
	}
	f.PageSize = auditPageSize + 1
	rows, err := s.db.R.ListAuditEvents(r.Context(), f)
	if err != nil {
		s.dbErr(w, r, err)
		return
	}
	var next *int64
	if len(rows) > auditPageSize {
		rows = rows[:auditPageSize]
		next = &rows[len(rows)-1].ID
	}
	out := make([]auditEventDTO, len(rows))
	for i, e := range rows {
		out[i] = toAuditEventDTO(e)
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"events": out, "next_before": next})
}

type auditChoice struct {
	Value string `json:"value"`
	Label string `json:"label"`
}

// choice is one entry of the user or vehicle filter.
func choice(id *int64, name string) auditChoice {
	if id == nil {
		return auditChoice{"name:" + name, name + " (deleted)"}
	}
	return auditChoice{fmt.Sprintf("id:%d", *id), name}
}

// handleAuditFilters lists who and what the log can be filtered by.
func (s *Server) handleAuditFilters(w http.ResponseWriter, r *http.Request) {
	users, err := s.db.R.ListAuditUsers(r.Context())
	if err != nil {
		s.dbErr(w, r, err)
		return
	}
	vehicles, err := s.db.R.ListAuditVehicles(r.Context())
	if err != nil {
		s.dbErr(w, r, err)
		return
	}
	u := make([]auditChoice, 0, len(users))
	for _, x := range users {
		if x.Name != "" {
			u = append(u, choice(x.UserID, x.Name))
		}
	}
	v := make([]auditChoice, 0, len(vehicles))
	seen := map[string]int{}
	for _, x := range vehicles {
		if x.Name != "" {
			c := choice(x.VehicleID, x.Name)
			seen[c.Label]++
			v = append(v, c)
		}
	}
	// Two vehicles of the same year, make and model are told apart by id.
	for i := range v {
		if id, ok := strings.CutPrefix(v[i].Value, "id:"); ok && seen[v[i].Label] > 1 {
			v[i].Label += " #" + id
		}
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"users": u, "vehicles": v})
}

// handleAuditExport sends every entry matching the filters as CSV. The log
// holds names, addresses and activity, so it needs a recent password
// re-entry, like a backup download, and is itself logged.
func (s *Server) handleAuditExport(w http.ResponseWriter, r *http.Request) {
	if !s.requireStepUp(w, r) {
		return
	}
	f, ok := auditFilter(r)
	if !ok {
		badRequest(w, "invalid filter")
		return
	}
	f.PageSize = auditExportBatch
	rows, err := s.db.R.ListAuditEvents(r.Context(), f)
	if err != nil {
		s.dbErr(w, r, err)
		return
	}
	p := principal(r)
	filters := r.URL.Query().Encode()
	if filters == "" {
		filters = "none"
	}
	s.audit(r, &p.User.ID, p.User.Username, "audit_exported", "filters: "+filters)

	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="drivestead-audit-log-%s.csv"`, s.now().UTC().Format("20060102")))
	cw := csv.NewWriter(w)
	_ = cw.Write([]string{"time_utc", "category", "event", "user", "vehicle", "ip", "user_agent", "detail"})
	for len(rows) > 0 {
		for _, e := range rows {
			category := "security"
			if isActivity(e.Event) {
				category = "activity"
			}
			user := sp(e.Username)
			if user == "" {
				user = sp(e.UsernameAttempted)
			}
			row := []string{time.Unix(e.CreatedAt, 0).UTC().Format(time.RFC3339), category, e.Event, user,
				sp(e.VehicleName), sp(e.Ip), sp(e.UserAgent), sp(e.Detail)}
			for i := range row {
				row[i] = csvSafe(row[i])
			}
			_ = cw.Write(row)
		}
		f.BeforeID = rows[len(rows)-1].ID
		if rows, err = s.db.R.ListAuditEvents(r.Context(), f); err != nil {
			// The status line is already sent: cut the download so a
			// partial file doesn't pass for a whole one.
			s.log.Error("audit export", "err", err)
			panic(http.ErrAbortHandler)
		}
	}
	cw.Flush()
}
