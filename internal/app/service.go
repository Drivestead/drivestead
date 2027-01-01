package app

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"time"

	"github.com/Drivestead/drivestead/internal/db/store"
	"github.com/Drivestead/drivestead/internal/httpx"
	"github.com/Drivestead/drivestead/internal/reminders"
	"github.com/Drivestead/drivestead/internal/units"
)

// defaultServiceTypes are seeded for every new account; users can add,
// rename and archive their own.
var defaultServiceTypes = []string{
	"Oil & filter change", "Tire rotation", "Tire replacement", "Brake pads", "Brake fluid",
	"Air filter", "Cabin air filter", "Coolant", "Transmission fluid", "Spark plugs",
	"Battery", "Wiper blades", "Alignment", "Inspection", "Other",
}

func seedServiceTypes(ctx context.Context, q *store.Queries, userID int64) error {
	for _, n := range defaultServiceTypes {
		if _, err := q.CreateServiceType(ctx, store.CreateServiceTypeParams{UserID: userID, Name: n}); err != nil {
			return err
		}
	}
	return nil
}

// --- service types ---

type serviceTypeDTO struct {
	ID       int64  `json:"id"`
	Name     string `json:"name"`
	Archived bool   `json:"archived"`
}

// handleListServiceTypes lists the caller's service types, or with
// ?vehicle_id= the types of that vehicle's owner (service records on a
// shared vehicle use the owner's types).
func (s *Server) handleListServiceTypes(w http.ResponseWriter, r *http.Request) {
	owner := uid(r)
	if v := r.URL.Query().Get("vehicle_id"); v != "" {
		vid, err := strconv.ParseInt(v, 10, 64)
		if err != nil || vid <= 0 {
			badRequest(w, "invalid vehicle_id")
			return
		}
		acc, ok := s.requireVehicle(w, r, vid, levelView)
		if !ok {
			return
		}
		owner = acc.OwnerID()
	}
	rows, err := s.db.R.ListServiceTypes(r.Context(), owner)
	if err != nil {
		s.dbErr(w, r, err)
		return
	}
	out := make([]serviceTypeDTO, len(rows))
	for i, t := range rows {
		out[i] = serviceTypeDTO{t.ID, t.Name, t.ArchivedAt != nil}
	}
	httpx.JSON(w, http.StatusOK, out)
}

func (s *Server) handleCreateServiceType(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Name string `json:"name"`
	}
	if err := httpx.Decode(w, r, &in); err != nil {
		badRequest(w, err.Error())
		return
	}
	v := validator{}
	name := v.reqText("name", in.Name, 80)
	if !v.ok() {
		httpx.FieldErrors(w, v)
		return
	}
	t, err := s.db.W.CreateServiceType(r.Context(), store.CreateServiceTypeParams{UserID: uid(r), Name: name})
	if err != nil {
		if isConstraint(err, "UNIQUE") {
			httpx.FieldErrors(w, map[string]string{"name": "that service type already exists"})
			return
		}
		s.dbErr(w, r, err)
		return
	}
	s.activity(r, nil, "service_type.create", "%q", t.Name)
	httpx.JSON(w, http.StatusCreated, serviceTypeDTO{t.ID, t.Name, false})
}

func (s *Server) handleUpdateServiceType(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r, "id")
	if !ok {
		notFound(w)
		return
	}
	var in struct {
		Name     string `json:"name"`
		Archived bool   `json:"archived"`
	}
	if err := httpx.Decode(w, r, &in); err != nil {
		badRequest(w, err.Error())
		return
	}
	v := validator{}
	name := v.reqText("name", in.Name, 80)
	if !v.ok() {
		httpx.FieldErrors(w, v)
		return
	}
	var archived *int64
	if in.Archived {
		archived = ptrI(s.unix())
	}
	t, err := s.db.W.UpdateServiceType(r.Context(), store.UpdateServiceTypeParams{Name: name, ArchivedAt: archived, ID: id, UserID: uid(r)})
	if err != nil {
		if isConstraint(err, "UNIQUE") {
			httpx.FieldErrors(w, map[string]string{"name": "that service type already exists"})
			return
		}
		s.dbErr(w, r, err)
		return
	}
	s.activity(r, nil, "service_type.update", "%q", t.Name)
	httpx.JSON(w, http.StatusOK, serviceTypeDTO{t.ID, t.Name, t.ArchivedAt != nil})
}

// --- service records ---

type partDTO struct {
	Name          string  `json:"name"`
	Brand         *string `json:"brand"`
	PartNumber    *string `json:"part_number"`
	Quantity      int64   `json:"quantity"`
	UnitCostCents *int64  `json:"unit_cost_cents"`
}

type serviceDTO struct {
	ID            int64     `json:"id"`
	VehicleID     int64     `json:"vehicle_id"`
	ServiceTypeID int64     `json:"service_type_id"`
	TypeName      string    `json:"type_name"`
	ServiceDate   string    `json:"service_date"`
	Odometer      *int64    `json:"odometer"`
	PerformedBy   string    `json:"performed_by"`
	ShopName      *string   `json:"shop_name"`
	CostCents     int64     `json:"cost_cents"`
	Notes         *string   `json:"notes"`
	Parts         []partDTO `json:"parts"`
	Repair        bool      `json:"repair"`
	CreatedAt     int64     `json:"created_at"`
	loggedBy
}

type serviceIn struct {
	ServiceTypeID int64     `json:"service_type_id"`
	ServiceDate   *string   `json:"service_date"`
	Odometer      *int64    `json:"odometer"`
	PerformedBy   string    `json:"performed_by"`
	ShopName      *string   `json:"shop_name"`
	CostCents     int64     `json:"cost_cents"`
	Notes         *string   `json:"notes"`
	Parts         []partDTO `json:"parts"`
	// Repair: something broke, rather than maintenance. Left out, a new record
	// is maintenance and a changed one stays what it was.
	Repair *bool `json:"repair"`
	// CompleteReminders: when true (default in the UI), open scheduled
	// services of the same type on this vehicle are completed / rolled forward.
	CompleteReminders bool `json:"complete_reminders"`
	// CompleteReminderID: the scheduled service this record was logged from
	// ("Mark done"). It is marked done whatever its type or date, and only
	// once. Read when a record is created.
	CompleteReminderID *int64 `json:"complete_reminder_id"`
	// FixesIssueIDs: open issues on the vehicle to close with this new record.
	FixesIssueIDs []int64 `json:"fixes_issue_ids"`
}

// handleDeleteServiceType removes a type nothing uses. Types on records or
// scheduled services can only be hidden.
func (s *Server) handleDeleteServiceType(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r, "id")
	if !ok {
		notFound(w)
		return
	}
	userID := uid(r)
	name := s.nameOf(r, "SELECT name FROM service_types WHERE id = ? AND user_id = ?", id, userID)
	n, err := s.db.W.DeleteUnusedServiceType(r.Context(), store.DeleteUnusedServiceTypeParams{ID: id, UserID: userID})
	if err != nil {
		s.dbErr(w, r, err)
		return
	}
	if n == 0 {
		if _, err := s.db.R.GetServiceType(r.Context(), store.GetServiceTypeParams{ID: id, UserID: userID}); err != nil {
			s.dbErr(w, r, err)
			return
		}
		httpx.Error(w, http.StatusConflict, "this type is used by a service record or scheduled service; hide it instead")
		return
	}
	s.activity(r, nil, "service_type.delete", "%q", name)
	w.WriteHeader(http.StatusNoContent)
}

func (in *serviceIn) validate() (string, validator) {
	v := validator{}
	date := v.date("service_date", in.ServiceDate, true)
	v.intRange("odometer", in.Odometer, 0, 10_000_000)
	v.oneOf("performed_by", in.PerformedBy, "diy", "shop")
	in.ShopName = v.text("shop_name", in.ShopName, 120, false)
	in.Notes = v.text("notes", in.Notes, 4000, false)
	if in.CostCents < 0 || in.CostCents > units.MaxCostCents {
		v["cost_cents"] = "out of range"
	}
	if len(in.Parts) > 100 {
		v["parts"] = "at most 100 parts"
	}
	for i := range in.Parts {
		p := &in.Parts[i]
		p.Name = v.reqText("parts", p.Name, 120)
		p.Brand = v.text("parts", p.Brand, 80, false)
		p.PartNumber = v.text("parts", p.PartNumber, 80, false)
		if p.Quantity <= 0 {
			p.Quantity = 1
		}
		if p.Quantity > 10000 {
			v["parts"] = "quantity too large"
		}
		v.intRange("parts", p.UnitCostCents, 0, units.MaxCostCents)
	}
	if date == nil {
		return "", v
	}
	return *date, v
}

func (s *Server) serviceDTO(ctx context.Context, acc vehicleAccess, names *nameCache, rec store.GetServiceRecordRow) (serviceDTO, error) {
	parts, err := s.db.R.ListServiceParts(ctx, store.ListServicePartsParams{ServiceRecordID: rec.ID, UserID: acc.OwnerID()})
	if err != nil {
		return serviceDTO{}, err
	}
	d := serviceDTO{ID: rec.ID, VehicleID: rec.VehicleID, ServiceTypeID: rec.ServiceTypeID, TypeName: rec.TypeName,
		ServiceDate: rec.ServiceDate, Odometer: rec.Odometer, PerformedBy: rec.PerformedBy, ShopName: rec.ShopName,
		CostCents: rec.CostCents, Notes: rec.Notes, Parts: make([]partDTO, len(parts)), Repair: rec.IsRepair == 1, CreatedAt: rec.CreatedAt,
		loggedBy: names.loggedBy(acc, rec.CreatedBy)}
	for i, p := range parts {
		d.Parts[i] = partDTO{p.Name, p.Brand, p.PartNumber, p.Quantity, p.UnitCostCents}
	}
	return d, nil
}

func (s *Server) handleListService(w http.ResponseWriter, r *http.Request) {
	vehicleID, ok := pathID(r, "id")
	if !ok {
		notFound(w)
		return
	}
	acc, ok := s.requireVehicle(w, r, vehicleID, levelView)
	if !ok {
		return
	}
	rows, err := s.db.R.ListServiceRecords(r.Context(), store.ListServiceRecordsParams{VehicleID: vehicleID, UserID: acc.OwnerID()})
	if err != nil {
		s.dbErr(w, r, err)
		return
	}
	names := s.newNameCache(r.Context())
	out := make([]serviceDTO, len(rows))
	for i, rec := range rows {
		if out[i], err = s.serviceDTO(r.Context(), acc, names, store.GetServiceRecordRow(rec)); err != nil {
			s.dbErr(w, r, err)
			return
		}
	}
	httpx.JSON(w, http.StatusOK, out)
}

func (s *Server) handleCreateService(w http.ResponseWriter, r *http.Request) {
	vehicleID, ok := pathID(r, "id")
	if !ok {
		notFound(w)
		return
	}
	acc, ok := s.requireVehicle(w, r, vehicleID, levelLog)
	if !ok {
		return
	}
	userID := acc.OwnerID() // records on a shared vehicle belong to its owner
	caller := uid(r)
	var in serviceIn
	if err := httpx.Decode(w, r, &in); err != nil {
		badRequest(w, err.Error())
		return
	}
	date, v := in.validate()
	if _, err := s.db.R.GetServiceType(r.Context(), store.GetServiceTypeParams{ID: in.ServiceTypeID, UserID: userID}); err != nil {
		v["service_type_id"] = "choose a service type"
	}
	if len(in.FixesIssueIDs) > 0 {
		msg, err := s.checkFixes(r.Context(), acc, in.FixesIssueIDs, date)
		if err != nil {
			s.dbErr(w, r, err)
			return
		}
		if msg != "" {
			v["fixes_issue_ids"] = msg
		}
	}
	var from *store.Reminder
	if in.CompleteReminderID != nil {
		rem, err := s.db.R.GetReminder(r.Context(), store.GetReminderParams{ID: *in.CompleteReminderID, UserID: userID})
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			s.dbErr(w, r, err)
			return
		}
		if err != nil || rem.VehicleID != vehicleID || rem.CompletedAt != nil {
			v["complete_reminder_id"] = "that scheduled service is not open on this vehicle"
		} else {
			from = &rem
		}
	}
	if !v.ok() {
		httpx.FieldErrors(w, v)
		return
	}
	var id int64
	var completed []int64
	var skipped []skippedReminder
	err := s.db.Tx(r.Context(), func(q *store.Queries) error {
		rec, err := q.CreateServiceRecord(r.Context(), store.CreateServiceRecordParams{
			UserID: userID, VehicleID: vehicleID, ServiceTypeID: in.ServiceTypeID, ServiceDate: date,
			Odometer: in.Odometer, PerformedBy: in.PerformedBy, ShopName: in.ShopName, CostCents: in.CostCents,
			Notes: in.Notes, IsRepair: b2i(in.Repair != nil && *in.Repair), CreatedBy: &caller, Now: s.unix(),
		})
		if err != nil {
			return err
		}
		id = rec.ID
		if err := s.writeParts(r.Context(), q, userID, rec.ID, in.Parts); err != nil {
			return err
		}
		for _, issue := range in.FixesIssueIDs {
			if _, err := q.FixIssue(r.Context(), store.FixIssueParams{FixedOn: &date, ServiceRecordID: &rec.ID, Now: s.unix(),
				ID: issue, VehicleID: vehicleID, UserID: userID}); err != nil {
				return err
			}
		}
		var except int64
		if from != nil {
			if err := s.completeLoggedReminder(r.Context(), q, *from, in.Odometer, date); err != nil {
				return err
			}
			except = from.ID
		}
		if in.CompleteReminders {
			completed, skipped, err = s.completeRemindersForService(r.Context(), q, userID, vehicleID, in.ServiceTypeID, in.Odometer, date, except)
		}
		if from != nil {
			completed = append([]int64{from.ID}, completed...)
		}
		return err
	})
	var invalid validationErr
	if from != nil && errors.As(err, &invalid) {
		httpx.FieldErrors(w, map[string]string{"odometer": invalid.Error()})
		return
	}
	if err != nil {
		s.dbErr(w, r, err)
		return
	}
	done := ""
	if len(completed) > 0 {
		done = fmt.Sprintf(", marked %d scheduled done", len(completed))
	}
	if n := len(in.FixesIssueIDs); n > 0 {
		done += fmt.Sprintf(", fixed %d issues", n)
	}
	s.activity(r, &acc.Vehicle, "service.create", "service %d on %s, %s%s", id, onVehicle(acc.Vehicle), date, done)
	rec, err := s.db.R.GetServiceRecord(r.Context(), store.GetServiceRecordParams{ID: id, UserID: userID})
	if err != nil {
		s.dbErr(w, r, err)
		return
	}
	d, err := s.serviceDTO(r.Context(), acc, s.newNameCache(r.Context()), rec)
	if err != nil {
		s.dbErr(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusCreated, map[string]any{"record": d, "completed_reminders": completed, "skipped_reminders": skipped})
}

func (s *Server) writeParts(ctx context.Context, q *store.Queries, userID, recID int64, parts []partDTO) error {
	if err := q.DeleteServiceParts(ctx, store.DeleteServicePartsParams{ServiceRecordID: recID, UserID: userID}); err != nil {
		return err
	}
	for _, p := range parts {
		if err := q.CreateServicePart(ctx, store.CreateServicePartParams{
			UserID: userID, ServiceRecordID: recID, Name: p.Name, Brand: p.Brand, PartNumber: p.PartNumber,
			Quantity: p.Quantity, UnitCostCents: p.UnitCostCents,
		}); err != nil {
			return err
		}
	}
	return nil
}

// skippedReminder is a scheduled service that a new record left alone.
type skippedReminder struct {
	ID    int64  `json:"id"`
	Title string `json:"title"`
}

// backdateGrace is how long before a schedule was created a service may be
// dated and still count towards it, where nothing else can tell the two apart.
const backdateGrace = 30 * 24 * time.Hour

// completeLoggedReminder marks done the scheduled service a record was logged
// from. Like "Mark done" it takes the vehicle's latest reading when the record
// has none.
func (s *Server) completeLoggedReminder(ctx context.Context, q *store.Queries, rem store.Reminder, odo *int64, date string) error {
	done, err := time.Parse(time.DateOnly, date)
	if err != nil {
		return err
	}
	if odo == nil {
		cur, err := q.VehicleMaxOdometer(ctx, store.VehicleMaxOdometerParams{VehicleID: rem.VehicleID, UserID: rem.UserID})
		if err != nil {
			return err
		}
		if cur > 0 {
			odo = &cur
		}
	}
	return s.applyCompletion(ctx, q, rem, odo, done)
}

// completeRemindersForService completes (or rolls forward, if recurring)
// open reminders linked to this service type on this vehicle. A record that
// is history to a reminder (see predatesSchedule) leaves it unchanged, so
// entering old receipts never rewrites the schedule.
func (s *Server) completeRemindersForService(ctx context.Context, q *store.Queries, userID, vehicleID, typeID int64, odo *int64, date string, except int64) (ids []int64, skipped []skippedReminder, err error) {
	open, err := q.OpenRemindersForServiceType(ctx, store.OpenRemindersForServiceTypeParams{
		VehicleID: vehicleID, UserID: userID, ServiceTypeID: &typeID})
	if err != nil {
		return nil, nil, err
	}
	done, err := time.Parse(time.DateOnly, date)
	if err != nil {
		return nil, nil, err
	}
	for _, rem := range open {
		if rem.ID == except {
			continue
		}
		if predatesSchedule(rem, odo, done) {
			skipped = append(skipped, skippedReminder{ID: rem.ID, Title: rem.Title})
			continue
		}
		if err := s.applyCompletion(ctx, q, rem, odo, done); err != nil {
			return nil, nil, err
		}
		ids = append(ids, rem.ID)
	}
	return ids, skipped, nil
}

// predatesSchedule reports whether a service done at odo on done is older
// than the schedule it would satisfy. For a recurring reminder that means it
// would move a due date or due odometer backwards. A one-off reminder, or a
// distance schedule when the record has no odometer reading, has nothing to
// compare, so the service date is held against when the reminder was made.
func predatesSchedule(rem store.Reminder, odo *int64, done time.Time) bool {
	old := done.Before(time.Unix(rem.CreatedAt, 0).UTC().Add(-backdateGrace))
	sched := repeatOf(rem)
	if !sched.Recurring() {
		return old
	}
	nextOdo, nextDate, err := reminders.Next(sched, odo, done, rem.DueOdometer)
	if err != nil {
		return false // applyCompletion reports it
	}
	if nextDate != nil && rem.DueDate != nil && nextDate.Format(time.DateOnly) < *rem.DueDate {
		return true
	}
	if nextOdo != nil && rem.DueOdometer != nil && *nextOdo < *rem.DueOdometer {
		return true
	}
	return rem.DueMode == reminders.ModeDistance && odo == nil && old
}

func (s *Server) handleUpdateService(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r, "id")
	if !ok {
		notFound(w)
		return
	}
	ref, err := s.serviceRef(r.Context(), id)
	acc, ok := s.requireRecord(w, r, ref, err, needChange)
	if !ok {
		return
	}
	userID := acc.OwnerID()
	var in serviceIn
	if err := httpx.Decode(w, r, &in); err != nil {
		badRequest(w, err.Error())
		return
	}
	date, v := in.validate()
	if _, err := s.db.R.GetServiceType(r.Context(), store.GetServiceTypeParams{ID: in.ServiceTypeID, UserID: userID}); err != nil {
		v["service_type_id"] = "choose a service type"
	}
	if !v.ok() {
		httpx.FieldErrors(w, v)
		return
	}
	var repair *int64
	if in.Repair != nil {
		repair = ptrI(b2i(*in.Repair))
	}
	err = s.db.Tx(r.Context(), func(q *store.Queries) error {
		if _, err := q.UpdateServiceRecord(r.Context(), store.UpdateServiceRecordParams{
			ServiceTypeID: in.ServiceTypeID, ServiceDate: date, Odometer: in.Odometer, PerformedBy: in.PerformedBy,
			ShopName: in.ShopName, CostCents: in.CostCents, Notes: in.Notes, IsRepair: repair, Now: s.unix(), ID: id, UserID: userID,
		}); err != nil {
			return err
		}
		return s.writeParts(r.Context(), q, userID, id, in.Parts)
	})
	if err != nil {
		s.dbErr(w, r, err)
		return
	}
	s.activity(r, &acc.Vehicle, "service.update", "service %d on %s, %s", id, onVehicle(acc.Vehicle), date)
	rec, err := s.db.R.GetServiceRecord(r.Context(), store.GetServiceRecordParams{ID: id, UserID: userID})
	if err != nil {
		s.dbErr(w, r, err)
		return
	}
	d, err := s.serviceDTO(r.Context(), acc, s.newNameCache(r.Context()), rec)
	if err != nil {
		s.dbErr(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusOK, d)
}

func (s *Server) handleDeleteService(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r, "id")
	if !ok {
		notFound(w)
		return
	}
	ref, err := s.serviceRef(r.Context(), id)
	acc, ok := s.requireRecord(w, r, ref, err, needChange)
	if !ok {
		return
	}
	userID := acc.OwnerID()
	cur, err := s.db.R.GetServiceRecord(r.Context(), store.GetServiceRecordParams{ID: id, UserID: userID})
	if err != nil {
		s.dbErr(w, r, err)
		return
	}
	atts, err := s.db.R.ListServiceAttachments(r.Context(), store.ListServiceAttachmentsParams{ServiceRecordID: &id, UserID: userID})
	if err != nil {
		s.dbErr(w, r, err)
		return
	}
	n, err := s.db.W.DeleteServiceRecord(r.Context(), store.DeleteServiceRecordParams{ID: id, UserID: userID})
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
	s.activity(r, &acc.Vehicle, "service.delete", "service %d (%s) on %s, %s", id, cur.TypeName, onVehicle(acc.Vehicle), cur.ServiceDate)
	w.WriteHeader(http.StatusNoContent)
}

// --- upgrades ---

type upgradeDTO struct {
	ID              int64   `json:"id"`
	VehicleID       int64   `json:"vehicle_id"`
	Category        string  `json:"category"`
	Name            string  `json:"name"`
	Brand           *string `json:"brand"`
	PartNumber      *string `json:"part_number"`
	CostCents       *int64  `json:"cost_cents"`
	Status          string  `json:"status"`
	InstallDate     *string `json:"install_date"`
	InstallOdometer *int64  `json:"install_odometer"`
	RemovedDate     *string `json:"removed_date"`
	RemovedOdometer *int64  `json:"removed_odometer"`
	Notes           *string `json:"notes"`
	CreatedAt       int64   `json:"created_at"`
	loggedBy
}

func toUpgradeDTO(u store.Upgrade, acc vehicleAccess, names *nameCache) upgradeDTO {
	return upgradeDTO{u.ID, u.VehicleID, u.Category, u.Name, u.Brand, u.PartNumber, u.CostCents, u.Status,
		u.InstallDate, u.InstallOdometer, u.RemovedDate, u.RemovedOdometer, u.Notes, u.CreatedAt,
		names.loggedBy(acc, u.CreatedBy)}
}

type upgradeIn struct {
	Category        string  `json:"category"`
	Name            string  `json:"name"`
	Brand           *string `json:"brand"`
	PartNumber      *string `json:"part_number"`
	CostCents       *int64  `json:"cost_cents"`
	Status          string  `json:"status"`
	InstallDate     *string `json:"install_date"`
	InstallOdometer *int64  `json:"install_odometer"`
	RemovedDate     *string `json:"removed_date"`
	RemovedOdometer *int64  `json:"removed_odometer"`
	Notes           *string `json:"notes"`
}

func (in *upgradeIn) validate() validator {
	v := validator{}
	in.Category = v.reqText("category", in.Category, 60)
	in.Name = v.reqText("name", in.Name, 120)
	in.Brand = v.text("brand", in.Brand, 80, false)
	in.PartNumber = v.text("part_number", in.PartNumber, 80, false)
	in.Notes = v.text("notes", in.Notes, 4000, false)
	v.oneOf("status", in.Status, "planned", "installed", "removed")
	in.InstallDate = v.date("install_date", in.InstallDate, false)
	in.RemovedDate = v.date("removed_date", in.RemovedDate, false)
	v.intRange("cost_cents", in.CostCents, 0, units.MaxCostCents)
	v.intRange("install_odometer", in.InstallOdometer, 0, 10_000_000)
	v.intRange("removed_odometer", in.RemovedOdometer, 0, 10_000_000)
	return v
}

func (s *Server) handleListUpgrades(w http.ResponseWriter, r *http.Request) {
	vehicleID, ok := pathID(r, "id")
	if !ok {
		notFound(w)
		return
	}
	acc, ok := s.requireVehicle(w, r, vehicleID, levelView)
	if !ok {
		return
	}
	userID := acc.OwnerID()
	rows, err := s.db.R.ListUpgrades(r.Context(), store.ListUpgradesParams{VehicleID: vehicleID, UserID: userID})
	if err != nil {
		s.dbErr(w, r, err)
		return
	}
	names := s.newNameCache(r.Context())
	out := make([]upgradeDTO, len(rows))
	for i, u := range rows {
		out[i] = toUpgradeDTO(u, acc, names)
	}
	// The owner's suggestions span all their vehicles. Anyone else gets only
	// the categories used on this one, so nothing leaks from the others.
	var cats []string
	if acc.IsOwner() {
		cats, _ = s.db.R.UpgradeCategories(r.Context(), userID)
	} else {
		cats = []string{}
		for _, u := range rows {
			cats = append(cats, u.Category)
		}
		slices.Sort(cats)
		cats = slices.Compact(cats)
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"upgrades": out, "categories": cats})
}

func (s *Server) handleCreateUpgrade(w http.ResponseWriter, r *http.Request) {
	vehicleID, ok := pathID(r, "id")
	if !ok {
		notFound(w)
		return
	}
	// Upgrades are the owner's: shared users can view them but not add them.
	acc, ok := s.requireVehicle(w, r, vehicleID, levelOwner)
	if !ok {
		return
	}
	userID := acc.OwnerID()
	var in upgradeIn
	if err := httpx.Decode(w, r, &in); err != nil {
		badRequest(w, err.Error())
		return
	}
	if v := in.validate(); !v.ok() {
		httpx.FieldErrors(w, v)
		return
	}
	u, err := s.db.W.CreateUpgrade(r.Context(), store.CreateUpgradeParams{
		UserID: userID, VehicleID: vehicleID, Category: in.Category, Name: in.Name, Brand: in.Brand,
		PartNumber: in.PartNumber, CostCents: in.CostCents, Status: in.Status, InstallDate: in.InstallDate,
		InstallOdometer: in.InstallOdometer, RemovedDate: in.RemovedDate, RemovedOdometer: in.RemovedOdometer,
		Notes: in.Notes, CreatedBy: &userID, Now: s.unix(),
	})
	if err != nil {
		s.dbErr(w, r, err)
		return
	}
	s.activity(r, &acc.Vehicle, "upgrade.create", "upgrade %d (%s) on %s", u.ID, u.Name, onVehicle(acc.Vehicle))
	httpx.JSON(w, http.StatusCreated, toUpgradeDTO(u, acc, s.newNameCache(r.Context())))
}

func (s *Server) handleUpdateUpgrade(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r, "id")
	if !ok {
		notFound(w)
		return
	}
	ref, err := s.upgradeRef(r.Context(), id)
	acc, ok := s.requireRecord(w, r, ref, err, needOwner)
	if !ok {
		return
	}
	var in upgradeIn
	if err := httpx.Decode(w, r, &in); err != nil {
		badRequest(w, err.Error())
		return
	}
	if v := in.validate(); !v.ok() {
		httpx.FieldErrors(w, v)
		return
	}
	u, err := s.db.W.UpdateUpgrade(r.Context(), store.UpdateUpgradeParams{
		Category: in.Category, Name: in.Name, Brand: in.Brand, PartNumber: in.PartNumber, CostCents: in.CostCents,
		Status: in.Status, InstallDate: in.InstallDate, InstallOdometer: in.InstallOdometer,
		RemovedDate: in.RemovedDate, RemovedOdometer: in.RemovedOdometer, Notes: in.Notes, Now: s.unix(),
		ID: id, UserID: acc.OwnerID(),
	})
	if err != nil {
		s.dbErr(w, r, err)
		return
	}
	s.activity(r, &acc.Vehicle, "upgrade.update", "upgrade %d (%s) on %s", u.ID, u.Name, onVehicle(acc.Vehicle))
	httpx.JSON(w, http.StatusOK, toUpgradeDTO(u, acc, s.newNameCache(r.Context())))
}

func (s *Server) handleDeleteUpgrade(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r, "id")
	if !ok {
		notFound(w)
		return
	}
	ref, err := s.upgradeRef(r.Context(), id)
	acc, ok := s.requireRecord(w, r, ref, err, needOwner)
	if !ok {
		return
	}
	userID := acc.OwnerID()
	name := s.nameOf(r, "SELECT name FROM upgrades WHERE id = ? AND user_id = ?", id, userID)
	atts, err := s.db.R.ListUpgradeAttachments(r.Context(), store.ListUpgradeAttachmentsParams{UpgradeID: &id, UserID: userID})
	if err != nil {
		s.dbErr(w, r, err)
		return
	}
	n, err := s.db.W.DeleteUpgrade(r.Context(), store.DeleteUpgradeParams{ID: id, UserID: userID})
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
	s.activity(r, &acc.Vehicle, "upgrade.delete", "upgrade %d (%s) on %s", id, name, onVehicle(acc.Vehicle))
	w.WriteHeader(http.StatusNoContent)
}

var _ = reminders.StatusOK
