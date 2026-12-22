package app

import (
	"context"
	"database/sql"
	"net/http"

	"github.com/Drivestead/drivestead/internal/db/store"
	"github.com/Drivestead/drivestead/internal/httpx"
)

// Per-vehicle access control.
//
// Every request that reads or writes a vehicle, or anything attached to a
// vehicle (fill-ups, service, upgrades, reminders, photos and receipts),
// resolves the caller's level for that vehicle here first. The level comes
// from the vehicle_access view (migration 0009), which is the single place
// that combines ownership, per-vehicle grants and "all vehicles" policies.
// Nothing is cached: a revoked grant stops working on the next request.
//
// Levels:
//
//	none   the vehicle does not exist for this caller: 404, never 403
//	view   read everything on the vehicle except its purchase price and date
//	log    view, plus add fill-ups and service records, edit/delete the
//	       entries this caller created, attach receipts to those entries,
//	       and mark scheduled services done
//	owner  everything
//
// After the check, handlers keep calling the existing queries scoped by the
// vehicle owner's user ID, so every query stays scoped twice (owner and
// vehicle) and records on a shared vehicle stay owned by the vehicle owner.
type accessLevel int

const (
	levelNone accessLevel = iota
	levelView
	levelLog
	levelOwner
)

const (
	grantView = "view"
	grantLog  = "log"
)

func parseLevel(s string) accessLevel {
	switch s {
	case "owner":
		return levelOwner
	case grantLog:
		return levelLog
	case grantView:
		return levelView
	}
	return levelNone
}

func (l accessLevel) String() string {
	switch l {
	case levelOwner:
		return "owner"
	case levelLog:
		return grantLog
	case levelView:
		return grantView
	}
	return "none"
}

// vehicleAccess is the caller's resolved access to one vehicle.
type vehicleAccess struct {
	Vehicle store.Vehicle
	Level   accessLevel
	Caller  int64
}

// OwnerID is the vehicle owner's user ID, which scopes every data query.
func (a vehicleAccess) OwnerID() int64 { return a.Vehicle.UserID }

func (a vehicleAccess) IsOwner() bool { return a.Level == levelOwner }

// canChange reports whether the caller may edit or delete a record on this
// vehicle that was created by createdBy (nil = the owner).
func (a vehicleAccess) canChange(createdBy *int64) bool {
	switch a.Level {
	case levelOwner:
		return true
	case levelLog:
		return createdBy != nil && *createdBy == a.Caller
	}
	return false
}

// vehicleAccessFor resolves a user's access to a vehicle. A vehicle the user
// can't reach returns sql.ErrNoRows, exactly like a missing one.
func (s *Server) vehicleAccessFor(ctx context.Context, userID, vehicleID int64) (vehicleAccess, error) {
	row, err := s.db.R.GetVehicleWithAccess(ctx, store.GetVehicleWithAccessParams{VehicleID: vehicleID, UserID: userID})
	if err != nil {
		return vehicleAccess{}, err
	}
	lvl := parseLevel(row.Level)
	if lvl == levelNone {
		return vehicleAccess{}, sql.ErrNoRows
	}
	// Defence in depth: the view only reports "owner" for the real owner.
	if (lvl == levelOwner) != (row.Vehicle.UserID == userID) {
		return vehicleAccess{}, sql.ErrNoRows
	}
	return vehicleAccess{Vehicle: row.Vehicle, Level: lvl, Caller: userID}, nil
}

// requireVehicle resolves the caller's access to a vehicle and enforces a
// minimum level. On failure it writes the response (404 when the caller
// can't see the vehicle at all, 403 when they can but not at this level).
func (s *Server) requireVehicle(w http.ResponseWriter, r *http.Request, vehicleID int64, min accessLevel) (vehicleAccess, bool) {
	acc, err := s.vehicleAccessFor(r.Context(), uid(r), vehicleID)
	if err != nil {
		s.dbErr(w, r, err)
		return vehicleAccess{}, false
	}
	if acc.Level < min {
		forbidLevel(w, acc.Level, min)
		return vehicleAccess{}, false
	}
	return acc, true
}

func forbidLevel(w http.ResponseWriter, have, need accessLevel) {
	msg := "you don't have access to do this"
	switch {
	case need == levelOwner:
		msg = "only the vehicle's owner can do this"
	case have == levelView:
		msg = "you have view-only access to this vehicle"
	}
	httpx.ErrorCode(w, http.StatusForbidden, "vehicle_access", msg)
}

// recordRef locates a record (by its own ID) on its vehicle.
type recordRef struct {
	VehicleID int64
	OwnerID   int64
	CreatedBy *int64
	// OwnerOnly hides the record from anyone but the owner, as if it did not
	// exist (a private expense and its receipts).
	OwnerOnly bool
}

// recordNeed is what the caller wants to do with a record.
type recordNeed int

const (
	needRead   recordNeed = iota // view or better
	needChange                   // owner, or a log user who created it
	needOwner                    // owner only
)

// requireRecord checks the caller's access to a record found through one of
// the *Ref queries. lookupErr is that query's error (sql.ErrNoRows -> 404).
func (s *Server) requireRecord(w http.ResponseWriter, r *http.Request, ref recordRef, lookupErr error, need recordNeed) (vehicleAccess, bool) {
	if lookupErr != nil {
		s.dbErr(w, r, lookupErr)
		return vehicleAccess{}, false
	}
	acc, err := s.vehicleAccessFor(r.Context(), uid(r), ref.VehicleID)
	if err != nil {
		s.dbErr(w, r, err)
		return vehicleAccess{}, false
	}
	if ref.OwnerOnly && !acc.IsOwner() {
		notFound(w)
		return vehicleAccess{}, false
	}
	if acc.OwnerID() != ref.OwnerID { // can't happen (composite FKs); fail closed
		notFound(w)
		return vehicleAccess{}, false
	}
	switch need {
	case needOwner:
		if !acc.IsOwner() {
			forbidLevel(w, acc.Level, levelOwner)
			return vehicleAccess{}, false
		}
	case needChange:
		if !acc.canChange(ref.CreatedBy) {
			if acc.Level == levelLog {
				httpx.ErrorCode(w, http.StatusForbidden, "vehicle_access", "you can only change entries you logged")
			} else {
				forbidLevel(w, acc.Level, levelLog)
			}
			return vehicleAccess{}, false
		}
	}
	return acc, true
}

func (s *Server) fuelRef(ctx context.Context, id int64) (recordRef, error) {
	x, err := s.db.R.FuelLogRef(ctx, id)
	return recordRef{VehicleID: x.VehicleID, OwnerID: x.UserID, CreatedBy: x.CreatedBy}, err
}

func (s *Server) serviceRef(ctx context.Context, id int64) (recordRef, error) {
	x, err := s.db.R.ServiceRecordRef(ctx, id)
	return recordRef{VehicleID: x.VehicleID, OwnerID: x.UserID, CreatedBy: x.CreatedBy}, err
}

func (s *Server) upgradeRef(ctx context.Context, id int64) (recordRef, error) {
	x, err := s.db.R.UpgradeRef(ctx, id)
	return recordRef{VehicleID: x.VehicleID, OwnerID: x.UserID, CreatedBy: x.CreatedBy}, err
}

func (s *Server) reminderRef(ctx context.Context, id int64) (recordRef, error) {
	x, err := s.db.R.ReminderRef(ctx, id)
	return recordRef{VehicleID: x.VehicleID, OwnerID: x.UserID, CreatedBy: x.CreatedBy}, err
}

func (s *Server) attachmentRef(ctx context.Context, id int64) (recordRef, error) {
	x, err := s.db.R.AttachmentRef(ctx, id)
	return recordRef{VehicleID: x.VehicleID, OwnerID: x.UserID, CreatedBy: x.CreatedBy, OwnerOnly: x.Private == 1}, err
}

func (s *Server) expenseRef(ctx context.Context, id int64) (recordRef, error) {
	x, err := s.db.R.ExpenseRef(ctx, id)
	return recordRef{VehicleID: x.VehicleID, OwnerID: x.UserID, CreatedBy: x.CreatedBy, OwnerOnly: x.Private == 1}, err
}

func (s *Server) recurrenceRef(ctx context.Context, id int64) (recordRef, error) {
	x, err := s.db.R.RecurrenceRef(ctx, id)
	return recordRef{VehicleID: x.VehicleID, OwnerID: x.UserID}, err
}

// accessibleVehicles lists every vehicle the user can reach with their level.
type accessibleVehicle struct {
	Vehicle       store.Vehicle
	Level         accessLevel
	OwnerUsername string
}

func (s *Server) accessibleVehicles(ctx context.Context, userID int64) ([]accessibleVehicle, error) {
	rows, err := s.db.R.ListAccessibleVehicles(ctx, userID)
	if err != nil {
		return nil, err
	}
	out := make([]accessibleVehicle, 0, len(rows))
	seen := map[int64]bool{}
	for _, row := range rows {
		lvl := parseLevel(row.Level)
		if lvl == levelNone || seen[row.Vehicle.ID] || (lvl == levelOwner) != (row.Vehicle.UserID == userID) {
			continue
		}
		seen[row.Vehicle.ID] = true
		out = append(out, accessibleVehicle{Vehicle: row.Vehicle, Level: lvl, OwnerUsername: row.OwnerUsername})
	}
	return out, nil
}

// usernames maps user IDs to usernames for "Logged by" labels.
type nameCache struct {
	s     *Server
	ctx   context.Context
	names map[int64]string
}

func (s *Server) newNameCache(ctx context.Context) *nameCache {
	return &nameCache{s: s, ctx: ctx, names: map[int64]string{}}
}

func (c *nameCache) get(id int64) string {
	if n, ok := c.names[id]; ok {
		return n
	}
	rows, err := c.s.db.R.UsernamesByIDs(c.ctx, []int64{id})
	if err != nil || len(rows) == 0 {
		c.names[id] = ""
		return ""
	}
	c.names[id] = rows[0].Username
	return rows[0].Username
}

// loggedBy is embedded in record DTOs so clients can show who entered a
// record and whether the caller may change it.
type loggedBy struct {
	CreatedBy *int64 `json:"created_by"`
	LoggedBy  string `json:"logged_by"`
	CanEdit   bool   `json:"can_edit"`
}

// A nil createdBy (the creator's account was deleted, or the row came from
// an import) shows no name, and only the owner may change the record.
func (c *nameCache) loggedBy(acc vehicleAccess, createdBy *int64) loggedBy {
	lb := loggedBy{CreatedBy: createdBy, CanEdit: acc.canChange(createdBy)}
	if createdBy != nil {
		lb.LoggedBy = c.get(*createdBy)
	}
	return lb
}
