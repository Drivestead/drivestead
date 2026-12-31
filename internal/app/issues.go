package app

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/http"

	"github.com/Drivestead/drivestead/internal/db/store"
	"github.com/Drivestead/drivestead/internal/httpx"
)

// Issues: problems noticed on a vehicle, open until they are fixed. Whoever
// may log entries on a vehicle may note one and change their own; the owner
// may change all of them. Photos go through the normal upload (issue_id).

const (
	maxVehicleIssues = 1000
	featureIssues    = "issues"
)

type issueDTO struct {
	ID              int64   `json:"id"`
	VehicleID       int64   `json:"vehicle_id"`
	VehicleName     string  `json:"vehicle_name"`
	Title           string  `json:"title"`
	Notes           *string `json:"notes"`
	Priority        string  `json:"priority"` // low | normal | high
	NoticedOn       string  `json:"noticed_on"`
	Odometer        *int64  `json:"odometer"`
	FixedOn         *string `json:"fixed_on"` // null while open
	ServiceRecordID *int64  `json:"service_record_id"`
	ServiceName     string  `json:"service_name"`
	ServiceDate     string  `json:"service_date"`
	Files           int64   `json:"files"`
	loggedBy
}

// issuesFor lists the issues on every vehicle the user can reach, or on one.
func (s *Server) issuesFor(ctx context.Context, userID, vehicleID int64) ([]issueDTO, error) {
	avs, err := s.accessibleVehicles(ctx, userID)
	if err != nil {
		return nil, err
	}
	access := map[int64]vehicleAccess{}
	for _, av := range avs {
		access[av.Vehicle.ID] = vehicleAccess{Vehicle: av.Vehicle, Level: av.Level, Caller: userID}
	}
	rows, err := s.db.R.ListAccessibleIssues(ctx, userID)
	if err != nil {
		return nil, err
	}
	names := s.newNameCache(ctx)
	out := []issueDTO{}
	for _, row := range rows {
		x := row.Issue
		acc, ok := access[x.VehicleID]
		if !ok || (vehicleID != 0 && x.VehicleID != vehicleID) {
			continue
		}
		out = append(out, issueDTO{ID: x.ID, VehicleID: x.VehicleID, VehicleName: vehicleName(acc.Vehicle), Title: x.Title, Notes: x.Notes, Priority: x.Priority,
			NoticedOn: x.NoticedOn, Odometer: x.Odometer, FixedOn: x.FixedOn, ServiceRecordID: x.ServiceRecordID,
			ServiceName: row.ServiceName, ServiceDate: row.ServiceDate, Files: row.Files, loggedBy: names.loggedBy(acc, x.CreatedBy)})
	}
	return out, nil
}

func (s *Server) handleListIssues(w http.ResponseWriter, r *http.Request) {
	var vehicleID int64
	if r.PathValue("id") != "" {
		id, ok := pathID(r, "id")
		if !ok {
			notFound(w)
			return
		}
		if _, ok := s.requireVehicle(w, r, id, levelView); !ok {
			return
		}
		vehicleID = id
	}
	out, err := s.issuesFor(r.Context(), uid(r), vehicleID)
	if err != nil {
		s.dbErr(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusOK, out)
}

type issueIn struct {
	Title           string  `json:"title"`
	Notes           *string `json:"notes"`
	Priority        string  `json:"priority"`
	NoticedOn       *string `json:"noticed_on"`
	Odometer        *int64  `json:"odometer"`
	FixedOn         *string `json:"fixed_on"`
	ServiceRecordID *int64  `json:"service_record_id"`
}

func (in *issueIn) validate() validator {
	v := validator{}
	in.Title = v.reqText("title", in.Title, 120)
	in.Notes = v.text("notes", in.Notes, 4000, false)
	if in.Priority == "" {
		in.Priority = "normal"
	}
	v.oneOf("priority", in.Priority, "low", "normal", "high")
	in.NoticedOn = v.date("noticed_on", in.NoticedOn, true)
	in.FixedOn = v.date("fixed_on", in.FixedOn, false)
	v.intRange("odometer", in.Odometer, 0, 10_000_000)
	if in.NoticedOn != nil && in.FixedOn != nil && *in.FixedOn < *in.NoticedOn {
		v["fixed_on"] = "must not be before the day it was noticed"
	}
	if in.ServiceRecordID != nil && in.FixedOn == nil && v["fixed_on"] == "" {
		v["fixed_on"] = "required when a service fixed it"
	}
	return v
}

// decodeIssue reads and checks the body, including that the service is on
// this vehicle.
func (s *Server) decodeIssue(w http.ResponseWriter, r *http.Request, vehicleID int64) (issueIn, bool) {
	var in issueIn
	if err := httpx.Decode(w, r, &in); err != nil {
		badRequest(w, err.Error())
		return in, false
	}
	v := in.validate()
	if in.ServiceRecordID != nil {
		ref, err := s.serviceRef(r.Context(), *in.ServiceRecordID)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			s.dbErr(w, r, err)
			return in, false
		}
		if err != nil || ref.VehicleID != vehicleID {
			v["service_record_id"] = "not found on this vehicle"
		}
	}
	if !v.ok() {
		httpx.FieldErrors(w, v)
		return in, false
	}
	return in, true
}

func (s *Server) respondIssue(w http.ResponseWriter, r *http.Request, status int, vehicleID, id int64) {
	list, err := s.issuesFor(r.Context(), uid(r), vehicleID)
	if err != nil {
		s.dbErr(w, r, err)
		return
	}
	for _, d := range list {
		if d.ID == id {
			httpx.JSON(w, status, d)
			return
		}
	}
	notFound(w)
}

func (s *Server) handleCreateIssue(w http.ResponseWriter, r *http.Request) {
	vehicleID, ok := pathID(r, "id")
	if !ok {
		notFound(w)
		return
	}
	acc, ok := s.requireVehicle(w, r, vehicleID, levelLog)
	if !ok {
		return
	}
	in, ok := s.decodeIssue(w, r, vehicleID)
	if !ok {
		return
	}
	n, err := s.db.R.CountVehicleIssues(r.Context(), vehicleID)
	if err != nil {
		s.dbErr(w, r, err)
		return
	}
	if n >= maxVehicleIssues {
		badRequest(w, fmt.Sprintf("at most %d issues per vehicle", maxVehicleIssues))
		return
	}
	caller := uid(r)
	x, err := s.db.W.CreateIssue(r.Context(), store.CreateIssueParams{
		UserID: acc.OwnerID(), VehicleID: vehicleID, Title: in.Title, Notes: in.Notes, Priority: in.Priority,
		NoticedOn: *in.NoticedOn, Odometer: in.Odometer, FixedOn: in.FixedOn, ServiceRecordID: in.ServiceRecordID,
		CreatedBy: &caller, Now: s.unix(),
	})
	if err != nil {
		s.dbErr(w, r, err)
		return
	}
	s.activity(r, &acc.Vehicle, "issue.create", "issue %d (%s) on %s", x.ID, x.Title, onVehicle(acc.Vehicle))
	s.respondIssue(w, r, http.StatusCreated, vehicleID, x.ID)
}

func (s *Server) issueRef(ctx context.Context, id int64) (recordRef, error) {
	x, err := s.db.R.IssueRef(ctx, id)
	return recordRef{VehicleID: x.VehicleID, OwnerID: x.UserID, CreatedBy: x.CreatedBy}, err
}

func (s *Server) requireIssue(w http.ResponseWriter, r *http.Request) (store.Issue, vehicleAccess, bool) {
	id, ok := pathID(r, "id")
	if !ok {
		notFound(w)
		return store.Issue{}, vehicleAccess{}, false
	}
	ref, err := s.issueRef(r.Context(), id)
	acc, ok := s.requireRecord(w, r, ref, err, needChange)
	if !ok {
		return store.Issue{}, acc, false
	}
	x, err := s.db.R.GetIssue(r.Context(), store.GetIssueParams{ID: id, UserID: acc.OwnerID()})
	if err != nil {
		s.dbErr(w, r, err)
		return x, acc, false
	}
	return x, acc, true
}

// handleUpdateIssue changes an issue. Setting fixed_on closes it, clearing it
// opens it again.
func (s *Server) handleUpdateIssue(w http.ResponseWriter, r *http.Request) {
	cur, acc, ok := s.requireIssue(w, r)
	if !ok {
		return
	}
	in, ok := s.decodeIssue(w, r, cur.VehicleID)
	if !ok {
		return
	}
	n, err := s.db.W.UpdateIssue(r.Context(), store.UpdateIssueParams{
		Title: in.Title, Notes: in.Notes, Priority: in.Priority, NoticedOn: *in.NoticedOn, Odometer: in.Odometer,
		FixedOn: in.FixedOn, ServiceRecordID: in.ServiceRecordID, Now: s.unix(), ID: cur.ID, UserID: acc.OwnerID(),
	})
	if err != nil {
		s.dbErr(w, r, err)
		return
	}
	if n == 0 {
		notFound(w)
		return
	}
	what := ""
	switch {
	case cur.FixedOn == nil && in.FixedOn != nil:
		what = ", marked fixed"
	case cur.FixedOn != nil && in.FixedOn == nil:
		what = ", opened again"
	}
	s.activity(r, &acc.Vehicle, "issue.update", "issue %d (%s) on %s%s", cur.ID, in.Title, onVehicle(acc.Vehicle), what)
	s.respondIssue(w, r, http.StatusOK, cur.VehicleID, cur.ID)
}

func (s *Server) handleDeleteIssue(w http.ResponseWriter, r *http.Request) {
	cur, acc, ok := s.requireIssue(w, r)
	if !ok {
		return
	}
	atts, err := s.db.R.ListIssueAttachments(r.Context(), store.ListIssueAttachmentsParams{IssueID: &cur.ID, UserID: acc.OwnerID()})
	if err != nil {
		s.dbErr(w, r, err)
		return
	}
	n, err := s.db.W.DeleteIssue(r.Context(), store.DeleteIssueParams{ID: cur.ID, UserID: acc.OwnerID()})
	if err != nil {
		s.dbErr(w, r, err)
		return
	}
	if n == 0 {
		notFound(w)
		return
	}
	for _, a := range atts {
		s.removeFiles(a.StorageKey)
	}
	s.activity(r, &acc.Vehicle, "issue.delete", "issue %d (%s) on %s", cur.ID, cur.Title, onVehicle(acc.Vehicle))
	w.WriteHeader(http.StatusNoContent)
}

// checkFixes checks the issues a new service record says it fixed: open ones
// on this vehicle that the caller may change, noticed by then. It returns a
// message for the form, or "".
func (s *Server) checkFixes(ctx context.Context, acc vehicleAccess, ids []int64, date string) (string, error) {
	if len(ids) > 100 {
		return "at most 100 issues", nil
	}
	for _, id := range ids {
		x, err := s.db.R.GetIssue(ctx, store.GetIssueParams{ID: id, UserID: acc.OwnerID()})
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return "", err
		}
		switch {
		case err != nil || x.VehicleID != acc.Vehicle.ID:
			return "an issue was not found on this vehicle", nil
		case !acc.canChange(x.CreatedBy):
			return "you can only mark issues fixed that you noted", nil
		case x.FixedOn != nil:
			return fmt.Sprintf("%q is already fixed", x.Title), nil
		case date != "" && x.NoticedOn > date:
			return fmt.Sprintf("%q was noticed after this service", x.Title), nil
		}
	}
	return "", nil
}
