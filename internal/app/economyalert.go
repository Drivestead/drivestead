package app

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"math"
	"net/http"
	"time"

	"github.com/Drivestead/drivestead/internal/db/store"
	"github.com/Drivestead/drivestead/internal/economy"
	"github.com/Drivestead/drivestead/internal/units"
)

// Fuel economy drop alert.
//
// It belongs to the vehicle's owner: their switch, threshold, units and
// channels, as for service reminders. A new full tank can raise it; editing or
// deleting fill-ups can only clear it, so imports, upgrades and corrections of
// old records never announce anything about the past. It is shown in the app at
// once and sent with the next round of reminder notices.

const (
	// dropFresh is how old the newest tank may be and still raise an alert.
	dropFresh = 14 * 24 * time.Hour
	// dropSendFor is how long an unsent notice is still worth sending.
	dropSendFor = 7 * 24 * time.Hour
)

type dropDTO struct {
	Usual       float64 `json:"usual"`
	Recent      float64 `json:"recent"`
	Percent     int     `json:"percent"`
	EconomyUnit string  `json:"economy_unit"`
	Tanks       []int64 `json:"fill_ids"` // fill-ups that close the recent tanks, oldest first
}

func (s *Server) vehicleSegments(ctx context.Context, v store.Vehicle) ([]economy.Segment, error) {
	logs, err := s.db.R.ListFuelLogs(ctx, store.ListFuelLogsParams{VehicleID: v.ID, UserID: v.UserID})
	if err != nil {
		return nil, err
	}
	return economy.Segments(fills(logs)), nil
}

// recovered reports whether an alerted vehicle is close enough to usual again
// for the alert to be armed anew. Half the threshold, so that a figure hovering
// at the line doesn't alert over and over.
func recovered(d economy.Drop, threshold int64) bool { return d.Percent < float64(threshold)/2 }

// checkEconomyDrop runs after a fill-up changes. newFill is the fill-up just
// added, or 0 for an edit or delete. Failures are logged: the fill-up is
// already saved.
func (s *Server) checkEconomyDrop(ctx context.Context, v store.Vehicle, newFill int64) {
	err := func() error {
		owner, err := s.db.R.GetUserByID(ctx, v.UserID)
		if err != nil {
			return err
		}
		segs, err := s.vehicleSegments(ctx, v)
		if err != nil {
			return err
		}
		d, ok := economy.CheckDrop(segs, v.OdometerUnit, owner.EconomyUnit)
		if !ok {
			return nil // not enough history to say either way
		}
		if recovered(d, owner.EconomyAlertPct) {
			return s.db.W.DeleteEconomyAlert(ctx, v.ID)
		}
		if newFill == 0 || owner.EconomyAlert != 1 || v.ArchivedAt != nil || d.Percent < float64(owner.EconomyAlertPct) ||
			d.Tanks[len(d.Tanks)-1] != newFill || s.now().Sub(time.Unix(d.LastAt, 0)) > dropFresh {
			return nil
		}
		return s.db.W.CreateEconomyAlert(ctx, store.CreateEconomyAlertParams{VehicleID: v.ID, RaisedAt: s.unix()})
	}()
	if err != nil {
		s.log.Error("fuel economy drop check", "vehicle_id", v.ID, "err", err)
	}
}

// dropFor describes a drop for display or for a notice.
func dropFor(u store.User, d economy.Drop) *dropDTO {
	return &dropDTO{Usual: d.Usual, Recent: d.Recent, Percent: int(math.Round(d.Percent)),
		EconomyUnit: u.EconomyUnit, Tanks: d.Tanks}
}

// economyDrop is the alert to show on a vehicle, or nil. segs are the
// vehicle's segments.
func (s *Server) economyDrop(ctx context.Context, owner store.User, v store.Vehicle, segs []economy.Segment) (*dropDTO, error) {
	if owner.EconomyAlert != 1 || v.ArchivedAt != nil {
		return nil, nil
	}
	a, err := s.db.R.GetEconomyAlert(ctx, v.ID)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil || a.DismissedAt != nil {
		return nil, err
	}
	d, ok := economy.CheckDrop(segs, v.OdometerUnit, owner.EconomyUnit)
	if !ok || recovered(d, owner.EconomyAlertPct) {
		return nil, nil
	}
	return dropFor(owner, d), nil
}

func (s *Server) handleDismissEconomyAlert(w http.ResponseWriter, r *http.Request) {
	vehicleID, ok := pathID(r, "id")
	if !ok {
		notFound(w)
		return
	}
	acc, ok := s.requireVehicle(w, r, vehicleID, levelOwner)
	if !ok {
		return
	}
	now := s.unix()
	n, err := s.db.W.DismissEconomyAlert(r.Context(), store.DismissEconomyAlertParams{DismissedAt: &now, VehicleID: vehicleID})
	if err != nil {
		s.dbErr(w, r, err)
		return
	}
	if n > 0 {
		s.activity(r, &acc.Vehicle, "fuel.alert_dismiss", "fuel economy alert on %s", onVehicle(acc.Vehicle))
	}
	w.WriteHeader(http.StatusNoContent)
}

// economyNotice is one vehicle's alert that at least one channel owes.
type economyNotice struct {
	channels
	vehicleID int64
	name      string
	drop      *dropDTO
}

var economyLabels = map[string]string{units.MPGUS: "MPG", units.KmPerL: "km/L", units.LPer100Km: "L/100 km"}

func (n economyNotice) summary() string {
	u := economyLabels[n.drop.EconomyUnit]
	return fmt.Sprintf("%s: averaging %.1f %s, usually %.1f", n.name, n.drop.Recent, u, n.drop.Usual)
}

// economyNotices picks the owner's unsent alerts that still hold. Those that
// no longer do (recovered, switched off, archived or too old) are settled here.
func (s *Server) economyNotices(ctx context.Context, u store.User, rows []store.ListOwedEconomyAlertsRow) []economyNotice {
	var out []economyNotice
	// One vehicle that can't be read must not hold back the owner's others.
	failed := func(id int64, err error) { s.log.Error("fuel economy drop: check", "vehicle_id", id, "err", err) }
	for _, row := range rows {
		v, err := s.db.R.GetVehicle(ctx, store.GetVehicleParams{ID: row.VehicleID, UserID: u.ID})
		if err != nil {
			failed(row.VehicleID, err)
			continue
		}
		var drop *dropDTO
		if s.now().Sub(time.Unix(row.RaisedAt, 0)) <= dropSendFor {
			segs, err := s.vehicleSegments(ctx, v)
			if err == nil {
				drop, err = s.economyDrop(ctx, u, v, segs)
			}
			if err != nil {
				failed(v.ID, err)
				continue
			}
			if drop != nil && drop.Percent < int(u.EconomyAlertPct) {
				continue // between recovery and the threshold: wait and see
			}
		}
		if drop == nil {
			s.markEconomyNotified(ctx, v.ID, channels{})
			continue
		}
		out = append(out, economyNotice{channels: channels{push: row.PushOwed == 1, email: row.EmailOwed == 1},
			vehicleID: v.ID, name: vehicleName(v), drop: drop})
	}
	return out
}

// markEconomyNotified records which channels are still owed.
func (s *Server) markEconomyNotified(ctx context.Context, vehicleID int64, owed channels) {
	if err := s.db.W.SetEconomyAlertOwed(ctx, store.SetEconomyAlertOwedParams{
		PushOwed: b2i(owed.push), EmailOwed: b2i(owed.email), VehicleID: vehicleID}); err != nil {
		s.log.Error("fuel economy drop: mark", "vehicle_id", vehicleID, "err", err)
	}
}
