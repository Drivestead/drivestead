package app

import (
	"database/sql"
	"errors"
	"fmt"
	"net/http"

	"github.com/Drivestead/drivestead/internal/db/store"
	"github.com/Drivestead/drivestead/internal/httpx"
)

// Admin management of per-vehicle sharing (see access.go).
//
// Each user has a vehicle access mode:
//
//	own       only the vehicles they own (default; no policy row)
//	all       every vehicle in the instance, at one level (view or log),
//	          including vehicles added later and vehicles other users own
//	specific  the vehicles listed in vehicle_grants, each with its own level
//
// Adding or raising access needs a step-up (password re-entry), like
// creating a user. Changes that only reduce access do not, so revoking stays
// fast. Every change is written to the audit log.

const (
	accessModeOwn      = "own"
	accessModeAll      = "all"
	accessModeSpecific = "specific"
)

// maxGrantsPerUser bounds the request size and the work a single PUT does.
const maxGrantsPerUser = 1000

type grantDTO struct {
	VehicleID int64  `json:"vehicle_id"`
	Level     string `json:"level"`
}

type adminVehicleDTO struct {
	ID            int64  `json:"id"`
	Name          string `json:"name"`
	OwnerID       int64  `json:"owner_id"`
	OwnerUsername string `json:"owner_username"`
	Archived      bool   `json:"archived"`
}

type vehicleAccessConfig struct {
	Mode     string     `json:"mode"`
	AllLevel *string    `json:"all_level"`
	Grants   []grantDTO `json:"grants"`
}

// vehicleAccessSummary is shown in the admin user list.
type vehicleAccessSummary struct {
	Mode         string  `json:"mode"`
	AllLevel     *string `json:"all_level,omitempty"`
	VehicleCount int64   `json:"vehicle_count"`
}

func (s *Server) handleAdminGetVehicleAccess(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r, "id")
	if !ok {
		notFound(w)
		return
	}
	ctx := r.Context()
	if _, err := s.db.R.GetUserByID(ctx, id); err != nil {
		s.dbErr(w, r, err)
		return
	}
	cfg := vehicleAccessConfig{Mode: accessModeOwn, Grants: []grantDTO{}}
	pol, err := s.db.R.GetVehicleAccessPolicy(ctx, id)
	switch {
	case err == nil:
		cfg.Mode, cfg.AllLevel = pol.Mode, pol.AllLevel
	case !errors.Is(err, sql.ErrNoRows):
		s.dbErr(w, r, err)
		return
	}
	if cfg.Mode == accessModeSpecific {
		grants, err := s.db.R.ListVehicleGrants(ctx, id)
		if err != nil {
			s.dbErr(w, r, err)
			return
		}
		for _, g := range grants {
			cfg.Grants = append(cfg.Grants, grantDTO{g.VehicleID, g.Level})
		}
	}
	// Vehicles that can be shared with this user: everyone else's. Only the
	// name and owner are shown, never VINs, plates, prices or notes.
	rows, err := s.db.R.ListVehiclesForAdmin(ctx)
	if err != nil {
		s.dbErr(w, r, err)
		return
	}
	vehicles := []adminVehicleDTO{}
	for _, v := range rows {
		if v.UserID == id {
			continue
		}
		vehicles = append(vehicles, adminVehicleDTO{ID: v.ID, Name: vehicleName(store.Vehicle{Year: v.Year, Make: v.Make, Model: v.Model}),
			OwnerID: v.UserID, OwnerUsername: v.OwnerUsername, Archived: v.ArchivedAt != nil})
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"access": cfg, "vehicles": vehicles})
}

func (s *Server) handleAdminPutVehicleAccess(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r, "id")
	if !ok {
		notFound(w)
		return
	}
	var in vehicleAccessConfig
	if err := httpx.Decode(w, r, &in); err != nil {
		badRequest(w, err.Error())
		return
	}
	ctx := r.Context()
	target, err := s.db.R.GetUserByID(ctx, id)
	if err != nil {
		s.dbErr(w, r, err)
		return
	}

	// Validate.
	f := map[string]string{}
	validLevel := func(l string) bool { return l == grantView || l == grantLog }
	switch in.Mode {
	case accessModeOwn:
		in.AllLevel, in.Grants = nil, nil
	case accessModeAll:
		if in.AllLevel == nil || !validLevel(*in.AllLevel) {
			f["all_level"] = "choose view or log"
		}
		in.Grants = nil
	case accessModeSpecific:
		in.AllLevel = nil
	default:
		f["mode"] = "must be own, all or specific"
	}
	if len(in.Grants) > maxGrantsPerUser {
		f["grants"] = fmt.Sprintf("at most %d vehicles", maxGrantsPerUser)
	}
	if len(f) > 0 {
		httpx.FieldErrors(w, f)
		return
	}
	rows, err := s.db.R.ListVehiclesForAdmin(ctx)
	if err != nil {
		s.dbErr(w, r, err)
		return
	}
	ownerOf := make(map[int64]int64, len(rows))
	for _, v := range rows {
		ownerOf[v.ID] = v.UserID
	}
	after := map[int64]accessLevel{}
	for _, g := range in.Grants {
		owner, exists := ownerOf[g.VehicleID]
		switch {
		case !exists:
			f["grants"] = "unknown vehicle"
		case owner == id:
			f["grants"] = "a user always has full access to their own vehicles"
		case !validLevel(g.Level):
			f["grants"] = "each vehicle's level must be view or log"
		case after[g.VehicleID] != levelNone:
			f["grants"] = "a vehicle is listed twice"
		}
		after[g.VehicleID] = parseLevel(g.Level)
	}
	if len(f) > 0 {
		httpx.FieldErrors(w, f)
		return
	}
	if in.Mode == accessModeAll {
		for vid, owner := range ownerOf {
			if owner != id {
				after[vid] = parseLevel(*in.AllLevel)
			}
		}
	}

	// Adding or raising access needs a recent password re-entry; reducing
	// access does not (fast revocation).
	beforeRows, err := s.db.R.ListEffectiveSharedAccess(ctx, id)
	if err != nil {
		s.dbErr(w, r, err)
		return
	}
	before := map[int64]accessLevel{}
	for _, b := range beforeRows {
		before[b.VehicleID] = parseLevel(b.Level)
	}
	raises := false
	for vid, lvl := range after {
		if lvl > before[vid] {
			raises = true
			break
		}
	}
	// "All vehicles" also covers vehicles added later, so moving to it, or
	// raising its level, is a grant even when no vehicle exists yet.
	if in.Mode == accessModeAll && parseLevel(*in.AllLevel) > s.currentAllLevel(r, id) {
		raises = true
	}
	if raises && !s.requireStepUp(w, r) {
		return
	}

	actor := principal(r).User
	now := s.unix()
	err = s.db.Tx(ctx, func(q *store.Queries) error {
		if err := q.DeleteVehicleGrants(ctx, id); err != nil {
			return err
		}
		if in.Mode == accessModeOwn {
			return q.DeleteVehicleAccessPolicy(ctx, id)
		}
		if err := q.UpsertVehicleAccessPolicy(ctx, store.UpsertVehicleAccessPolicyParams{
			UserID: id, Mode: in.Mode, AllLevel: in.AllLevel, UpdatedBy: &actor.ID, Now: now,
		}); err != nil {
			return err
		}
		for _, g := range in.Grants {
			if err := q.InsertVehicleGrant(ctx, store.InsertVehicleGrantParams{
				VehicleID: g.VehicleID, UserID: id, Level: g.Level, GrantedBy: &actor.ID, Now: now,
			}); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		s.dbErr(w, r, err)
		return
	}
	detail := "by " + actor.Username + "; mode=" + in.Mode
	switch in.Mode {
	case accessModeAll:
		detail += " level=" + *in.AllLevel
	case accessModeSpecific:
		var nLog, nView int
		for _, g := range in.Grants {
			if g.Level == grantLog {
				nLog++
			} else {
				nView++
			}
		}
		detail += fmt.Sprintf(" vehicles=%d (log %d, view %d)", len(in.Grants), nLog, nView)
	}
	s.audit(r, &id, target.Username, "vehicle_access_changed", detail)
	if in.Grants == nil {
		in.Grants = []grantDTO{}
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"access": in})
}

// currentAllLevel is the user's stored "all vehicles" level, or none.
func (s *Server) currentAllLevel(r *http.Request, userID int64) accessLevel {
	pol, err := s.db.R.GetVehicleAccessPolicy(r.Context(), userID)
	if err != nil || pol.Mode != accessModeAll || pol.AllLevel == nil {
		return levelNone
	}
	return parseLevel(*pol.AllLevel)
}

// vehicleAccessSummaries returns each user's access mode for the admin list.
func (s *Server) vehicleAccessSummaries(r *http.Request) (map[int64]vehicleAccessSummary, error) {
	rows, err := s.db.R.ListVehicleAccessPolicies(r.Context())
	if err != nil {
		return nil, err
	}
	out := make(map[int64]vehicleAccessSummary, len(rows))
	for _, p := range rows {
		out[p.UserID] = vehicleAccessSummary{Mode: p.Mode, AllLevel: p.AllLevel, VehicleCount: p.GrantCount}
	}
	return out, nil
}
