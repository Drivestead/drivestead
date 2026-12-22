package app

import (
	"context"
	"time"

	"github.com/Drivestead/drivestead/internal/db/store"
	"github.com/Drivestead/drivestead/internal/odometer"
	"github.com/Drivestead/drivestead/internal/reminders"
)

// estimateDTO is the mileage projection for one open distance-based
// reminder. Distances are in the vehicle's odometer unit.
type estimateDTO struct {
	DueDate           string  `json:"due_date"`           // predicted civil date the due odometer is reached
	DaysRemaining     int     `json:"days_remaining"`     // negative: probably passed that many days ago
	DistanceRemaining int64   `json:"distance_remaining"` // from today's estimated odometer; negative when probably past
	Odometer          int64   `json:"odometer"`           // estimated odometer today
	RatePerDay        float64 `json:"rate_per_day"`
	Confidence        string  `json:"confidence"`       // high, medium or low
	Reason            string  `json:"reason,omitempty"` // why confidence is below high
	Readings          int     `json:"readings"`         // readings the rate is based on
	SpanDays          int     `json:"span_days"`
	LastReadingDate   string  `json:"last_reading_date"`
}

// projectVehicle estimates a vehicle's odometer today from readings in the
// projection window. It only reads rows owned by userID (every query filters
// by user_id).
func (s *Server) projectVehicle(ctx context.Context, userID int64, veh store.Vehicle, knownMax int64, tz string, today time.Time) (odometer.Projection, error) {
	if veh.ArchivedAt != nil {
		return odometer.Project(odometer.Input{Archived: true}), nil
	}
	loc, err := time.LoadLocation(tz)
	if err != nil {
		loc = time.UTC
	}
	since := today.AddDate(0, 0, -odometer.LookbackDays)
	// The fuel cutoff is a day early so a fill-up late on the first day in
	// any zone isn't lost; Project trims to the window by civil date anyway.
	sinceUnix := time.Date(since.Year(), since.Month(), since.Day(), 0, 0, 0, 0, loc).AddDate(0, 0, -1).Unix()

	fuel, err := s.db.R.VehicleFuelOdometerReadings(ctx, store.VehicleFuelOdometerReadingsParams{
		VehicleID: veh.ID, UserID: userID, SinceUnix: sinceUnix,
	})
	if err != nil {
		return odometer.Projection{}, err
	}
	dated, err := s.db.R.VehicleDatedOdometerReadings(ctx, store.VehicleDatedOdometerReadingsParams{
		VehicleID: veh.ID, UserID: userID, SinceDay: since.Format(time.DateOnly),
	})
	if err != nil {
		return odometer.Projection{}, err
	}
	readings := make([]odometer.Reading, 0, len(fuel)+len(dated))
	for _, f := range fuel {
		t := time.Unix(f.FilledAt, 0).In(loc)
		day := time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, time.UTC)
		readings = append(readings, odometer.Reading{Day: day, Odometer: f.Odometer})
	}
	for _, d := range dated {
		day, err := reminders.ParseDate(d.Day)
		if err != nil {
			continue // CHECK constraints make this unreachable; skip rather than fail the page
		}
		readings = append(readings, odometer.Reading{Day: day, Odometer: d.Odometer})
	}
	return odometer.Project(odometer.Input{Readings: readings, Today: today, KnownMax: knownMax}), nil
}

// estimateFor builds the DTO from a projection and an evaluated result, or
// nil when no projection applies to this reminder.
func estimateFor(p odometer.Projection, res reminders.Result, today time.Time) *estimateDTO {
	if res.ProjectedDays == nil || res.ProjectedDistanceRemaining == nil {
		return nil
	}
	return &estimateDTO{
		DueDate:           today.AddDate(0, 0, *res.ProjectedDays).Format(time.DateOnly),
		DaysRemaining:     *res.ProjectedDays,
		DistanceRemaining: *res.ProjectedDistanceRemaining,
		Odometer:          p.Odometer,
		RatePerDay:        p.RatePerDay,
		Confidence:        p.Confidence,
		Reason:            p.Reason,
		Readings:          p.Readings,
		SpanDays:          p.SpanDays,
		LastReadingDate:   p.LastDay.Format(time.DateOnly),
	}
}
