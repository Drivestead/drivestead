package app

import (
	"fmt"
	"net/http"
	"time"

	"github.com/Drivestead/drivestead/internal/db/store"
)

// Everyday activity (records added, changed and deleted) shares the audit
// table with security events. Its event names are "<record>.<action>";
// security event names never contain a dot. The two import events predate
// that convention and are listed in the queries by name.

// activity records an everyday change under the signed-in user or API key.
// Call it only after the change is saved. Like audit, a failed write is
// logged and never fails the request.
//
// The detail should be enough to recognise the record (vehicle, date, id).
// Don't put notes, document numbers, plates, VINs or field values in it.
// vehicle is nil for records that belong to no single vehicle.
func (s *Server) activity(r *http.Request, vehicle *store.Vehicle, event, format string, args ...any) {
	p := principal(r)
	detail := fmt.Sprintf(format, args...)
	if p.APIKey != nil {
		detail = fmt.Sprintf("via API key %q: %s", p.APIKey.Name, detail)
	}
	s.auditVehicle(r, &p.User.ID, p.User.Username, event, detail, vehicle)
}

// onVehicle names a vehicle in an activity entry.
func onVehicle(v store.Vehicle) string {
	return fmt.Sprintf("%s (vehicle %d)", vehicleName(v), v.ID)
}

// nameOf reads one label for an activity entry, such as the name of a row
// that is about to be deleted. It returns "" if there is none.
func (s *Server) nameOf(r *http.Request, query string, args ...any) string {
	var name string
	_ = s.db.Read.QueryRowContext(r.Context(), query, args...).Scan(&name)
	return name
}

// day formats a timestamp as a date in the caller's time zone.
func (s *Server) day(r *http.Request, unix int64) string {
	loc, err := time.LoadLocation(principal(r).User.Timezone)
	if err != nil {
		loc = time.UTC
	}
	return time.Unix(unix, 0).In(loc).Format(time.DateOnly)
}

// importVehicle is the vehicle an import's rows are on, or nil if they are
// spread over several.
func (s *Server) importVehicle(r *http.Request, userID, batchID int64) *store.Vehicle {
	var v store.Vehicle
	err := s.db.Read.QueryRowContext(r.Context(), `
		WITH rows(vid) AS (
			SELECT f.vehicle_id FROM import_records i JOIN fuel_logs f ON f.id = i.entity_id
				WHERE i.batch_id = ?1 AND i.user_id = ?2 AND i.entity = 'fuel'
			UNION ALL SELECT s.vehicle_id FROM import_records i JOIN service_records s ON s.id = i.entity_id
				WHERE i.batch_id = ?1 AND i.user_id = ?2 AND i.entity = 'service'
			UNION ALL SELECT u.vehicle_id FROM import_records i JOIN upgrades u ON u.id = i.entity_id
				WHERE i.batch_id = ?1 AND i.user_id = ?2 AND i.entity = 'upgrade'
			UNION ALL SELECT e.vehicle_id FROM import_extra_records i JOIN expenses e ON e.id = i.entity_id
				WHERE i.batch_id = ?1 AND i.user_id = ?2 AND i.entity = 'expense'
			UNION ALL SELECT m.vehicle_id FROM import_extra_records i JOIN reminders m ON m.id = i.entity_id
				WHERE i.batch_id = ?1 AND i.user_id = ?2 AND i.entity = 'reminder'
			UNION ALL SELECT w.vehicle_id FROM import_extra_records i JOIN warranties w ON w.id = i.entity_id
				WHERE i.batch_id = ?1 AND i.user_id = ?2 AND i.entity = 'warranty'
			UNION ALL SELECT i.entity_id FROM import_extra_records i
				WHERE i.batch_id = ?1 AND i.user_id = ?2 AND i.entity = 'vehicle')
		SELECT v.id, v.year, v.make, v.model FROM vehicles v
		WHERE v.id IN (SELECT vid FROM rows) AND (SELECT COUNT(DISTINCT vid) FROM rows) = 1`,
		batchID, userID).Scan(&v.ID, &v.Year, &v.Make, &v.Model)
	if err != nil {
		return nil
	}
	return &v
}
