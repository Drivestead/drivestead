package app

import (
	"context"
	"net/http"
	"strings"

	"github.com/Drivestead/drivestead/internal/db/store"
	"github.com/Drivestead/drivestead/internal/httpx"
	"github.com/Drivestead/drivestead/internal/units"
)

type vehicleDTO struct {
	ID                 int64   `json:"id"`
	Year               *int64  `json:"year"`
	Make               string  `json:"make"`
	Model              string  `json:"model"`
	Trim               *string `json:"trim"`
	VIN                *string `json:"vin"`
	Plate              *string `json:"plate"`
	OdometerUnit       string  `json:"odometer_unit"`
	PurchaseDate       *string `json:"purchase_date"`
	PurchasePriceCents *int64  `json:"purchase_price_cents"`
	PurchaseOdometer   *int64  `json:"purchase_odometer"`
	Notes              *string `json:"notes"`
	Archived           bool    `json:"archived"`
	CoverAttachmentID  *int64  `json:"cover_attachment_id"`
	CurrentOdometer    int64   `json:"current_odometer"`
	CreatedAt          int64   `json:"created_at"`
	UpdatedAt          int64   `json:"updated_at"`
	// Access is the caller's level: owner, log or view.
	Access        string          `json:"access"`
	OwnerUsername *string         `json:"owner_username,omitempty"` // set when the caller isn't the owner
	SharedWith    []sharedWithDTO `json:"shared_with,omitempty"`    // owner only, single-vehicle GET
}

func toVehicleDTO(v store.Vehicle) vehicleDTO {
	return vehicleDTO{
		ID: v.ID, Year: v.Year, Make: v.Make, Model: v.Model, Trim: v.Trim, VIN: v.Vin, Plate: v.Plate,
		OdometerUnit: v.OdometerUnit, PurchaseDate: v.PurchaseDate, PurchasePriceCents: v.PurchasePriceCents,
		PurchaseOdometer: v.PurchaseOdometer, Notes: v.Notes, Archived: v.ArchivedAt != nil,
		CreatedAt: v.CreatedAt, UpdatedAt: v.UpdatedAt,
	}
}

type vehicleIn struct {
	Year               *int64  `json:"year"`
	Make               string  `json:"make"`
	Model              string  `json:"model"`
	Trim               *string `json:"trim"`
	VIN                *string `json:"vin"`
	Plate              *string `json:"plate"`
	OdometerUnit       string  `json:"odometer_unit"`
	PurchaseDate       *string `json:"purchase_date"`
	PurchasePriceCents *int64  `json:"purchase_price_cents"`
	PurchaseOdometer   *int64  `json:"purchase_odometer"`
	Notes              *string `json:"notes"`
	Archived           bool    `json:"archived"`
}

func (in *vehicleIn) validate() validator {
	v := validator{}
	in.Make = v.reqText("make", in.Make, 60)
	in.Model = v.reqText("model", in.Model, 60)
	in.Trim = v.text("trim", in.Trim, 60, false)
	in.VIN = v.text("vin", in.VIN, 17, false)
	if in.VIN != nil {
		up := strings.ToUpper(*in.VIN)
		in.VIN = &up
		if strings.ContainsAny(up, "IOQ ") && len(up) == 17 {
			v["vin"] = "a 17-character VIN never contains I, O or Q"
		}
	}
	in.Plate = v.text("plate", in.Plate, 20, false)
	in.Notes = v.text("notes", in.Notes, 4000, false)
	in.PurchaseDate = v.date("purchase_date", in.PurchaseDate, false)
	v.intRange("year", in.Year, 1886, 2100)
	v.intRange("purchase_price_cents", in.PurchasePriceCents, 0, units.MaxCostCents)
	v.intRange("purchase_odometer", in.PurchaseOdometer, 0, 10_000_000)
	if in.OdometerUnit == "" {
		in.OdometerUnit = units.Miles
	}
	if !units.ValidDistance(in.OdometerUnit) {
		v["odometer_unit"] = "must be mi or km"
	}
	return v
}

// sharedWithDTO is someone other than the owner who can reach a vehicle.
type sharedWithDTO struct {
	UserID   int64  `json:"user_id"`
	Username string `json:"username"`
	Level    string `json:"level"`
	Disabled bool   `json:"disabled"`
}

// vehicleDTOs builds DTOs for vehicles the caller can reach. Purchase price
// and date are the owner's private financial details and are blanked for
// everyone else.
func (s *Server) vehicleDTOs(ctx context.Context, vs []accessibleVehicle) ([]vehicleDTO, error) {
	coverBy := map[int64]int64{}
	owners := map[int64]bool{}
	for _, av := range vs {
		if owners[av.Vehicle.UserID] {
			continue
		}
		owners[av.Vehicle.UserID] = true
		covers, err := s.db.R.CoverForVehicles(ctx, av.Vehicle.UserID)
		if err != nil {
			return nil, err
		}
		for _, c := range covers {
			coverBy[c.VehicleID] = c.ID
		}
	}
	out := make([]vehicleDTO, len(vs))
	for i, av := range vs {
		v := av.Vehicle
		out[i] = toVehicleDTO(v)
		out[i].Access = av.Level.String()
		if av.Level != levelOwner {
			out[i].PurchasePriceCents, out[i].PurchaseDate = nil, nil
			owner := av.OwnerUsername
			out[i].OwnerUsername = &owner
		}
		if id, ok := coverBy[v.ID]; ok {
			out[i].CoverAttachmentID = &id
		}
		odo, err := s.db.R.VehicleMaxOdometer(ctx, store.VehicleMaxOdometerParams{VehicleID: v.ID, UserID: v.UserID})
		if err != nil {
			return nil, err
		}
		out[i].CurrentOdometer = odo
	}
	return out, nil
}

func (s *Server) handleListVehicles(w http.ResponseWriter, r *http.Request) {
	vs, err := s.accessibleVehicles(r.Context(), uid(r))
	if err != nil {
		s.dbErr(w, r, err)
		return
	}
	out, err := s.vehicleDTOs(r.Context(), vs)
	if err != nil {
		s.dbErr(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusOK, out)
}

func (s *Server) handleGetVehicle(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r, "id")
	if !ok {
		notFound(w)
		return
	}
	acc, ok := s.requireVehicle(w, r, id, levelView)
	if !ok {
		return
	}
	owner := ""
	if !acc.IsOwner() {
		names := s.newNameCache(r.Context())
		owner = names.get(acc.OwnerID())
	}
	out, err := s.vehicleDTOs(r.Context(), []accessibleVehicle{{Vehicle: acc.Vehicle, Level: acc.Level, OwnerUsername: owner}})
	if err != nil {
		s.dbErr(w, r, err)
		return
	}
	d := out[0]
	if acc.IsOwner() {
		// The owner can see exactly who else can reach this vehicle.
		rows, err := s.db.R.ListVehicleSharedWith(r.Context(), id)
		if err != nil {
			s.dbErr(w, r, err)
			return
		}
		d.SharedWith = make([]sharedWithDTO, len(rows))
		for i, x := range rows {
			d.SharedWith[i] = sharedWithDTO{UserID: x.ID, Username: x.Username, Level: x.Level, Disabled: x.DisabledAt != nil}
		}
	}
	httpx.JSON(w, http.StatusOK, d)
}

func (s *Server) handleCreateVehicle(w http.ResponseWriter, r *http.Request) {
	var in vehicleIn
	if err := httpx.Decode(w, r, &in); err != nil {
		badRequest(w, err.Error())
		return
	}
	if v := in.validate(); !v.ok() {
		httpx.FieldErrors(w, v)
		return
	}
	veh, err := s.db.W.CreateVehicle(r.Context(), store.CreateVehicleParams{
		UserID: uid(r), Year: in.Year, Make: in.Make, Model: in.Model, Trim: in.Trim, Vin: in.VIN,
		Plate: in.Plate, OdometerUnit: in.OdometerUnit, PurchaseDate: in.PurchaseDate,
		PurchasePriceCents: in.PurchasePriceCents, PurchaseOdometer: in.PurchaseOdometer, Notes: in.Notes,
		Now: s.unix(),
	})
	if err != nil {
		if isConstraint(err, "UNIQUE") {
			httpx.FieldErrors(w, map[string]string{"vin": "you already have a vehicle with this VIN"})
			return
		}
		s.dbErr(w, r, err)
		return
	}
	s.activity(r, &veh, "vehicle.create", "%s", onVehicle(veh))
	d := toVehicleDTO(veh)
	d.Access = levelOwner.String()
	httpx.JSON(w, http.StatusCreated, d)
}

func (s *Server) handleUpdateVehicle(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r, "id")
	if !ok {
		notFound(w)
		return
	}
	var in vehicleIn
	if err := httpx.Decode(w, r, &in); err != nil {
		badRequest(w, err.Error())
		return
	}
	if v := in.validate(); !v.ok() {
		httpx.FieldErrors(w, v)
		return
	}
	acc, ok := s.requireVehicle(w, r, id, levelOwner)
	if !ok {
		return
	}
	cur := acc.Vehicle
	archived := cur.ArchivedAt
	if in.Archived && archived == nil {
		archived = ptrI(s.unix())
	} else if !in.Archived {
		archived = nil
	}
	veh, err := s.db.W.UpdateVehicle(r.Context(), store.UpdateVehicleParams{
		Year: in.Year, Make: in.Make, Model: in.Model, Trim: in.Trim, Vin: in.VIN, Plate: in.Plate,
		OdometerUnit: in.OdometerUnit, PurchaseDate: in.PurchaseDate, PurchasePriceCents: in.PurchasePriceCents,
		PurchaseOdometer: in.PurchaseOdometer, Notes: in.Notes, ArchivedAt: archived, Now: s.unix(),
		ID: id, UserID: uid(r),
	})
	if err != nil {
		if isConstraint(err, "UNIQUE") {
			httpx.FieldErrors(w, map[string]string{"vin": "you already have a vehicle with this VIN"})
			return
		}
		s.dbErr(w, r, err)
		return
	}
	change := ""
	if (cur.ArchivedAt == nil) != (veh.ArchivedAt == nil) {
		change = map[bool]string{true: ", archived", false: ", unarchived"}[veh.ArchivedAt != nil]
	}
	s.activity(r, &veh, "vehicle.update", "%s%s", onVehicle(veh), change)
	d := toVehicleDTO(veh)
	d.Access = levelOwner.String()
	httpx.JSON(w, http.StatusOK, d)
}

func (s *Server) handleDeleteVehicle(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r, "id")
	if !ok {
		notFound(w)
		return
	}
	acc, ok := s.requireVehicle(w, r, id, levelOwner)
	if !ok {
		return
	}
	// Counted before the delete: the records go with the vehicle.
	records := s.nameOf(r, `SELECT printf('%d fill-ups, %d service, %d upgrades, %d expenses, %d documents, %d reminders, %d tire sets, %d issues',
		(SELECT COUNT(*) FROM fuel_logs WHERE vehicle_id = ?1),
		(SELECT COUNT(*) FROM service_records WHERE vehicle_id = ?1),
		(SELECT COUNT(*) FROM upgrades WHERE vehicle_id = ?1),
		(SELECT COUNT(*) FROM expenses WHERE vehicle_id = ?1),
		(SELECT COUNT(*) FROM documents WHERE vehicle_id = ?1),
		(SELECT COUNT(*) FROM reminders WHERE vehicle_id = ?1),
		(SELECT COUNT(*) FROM tire_sets WHERE vehicle_id = ?1),
		(SELECT COUNT(*) FROM issues WHERE vehicle_id = ?1))`, id)
	// Collect files first: the cascade removes rows, not files.
	atts, err := s.db.R.ListVehicleAttachments(r.Context(), store.ListVehicleAttachmentsParams{VehicleID: id, UserID: uid(r)})
	if err != nil {
		s.dbErr(w, r, err)
		return
	}
	docFiles, err := s.db.R.ListVehicleDocumentFiles(r.Context(), store.ListVehicleDocumentFilesParams{VehicleID: id, UserID: uid(r)})
	if err != nil {
		s.dbErr(w, r, err)
		return
	}
	n, err := s.db.W.DeleteVehicle(r.Context(), store.DeleteVehicleParams{ID: id, UserID: uid(r)})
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
	for _, f := range docFiles {
		s.removeFiles(f.StorageKey)
	}
	s.activity(r, &store.Vehicle{Year: acc.Vehicle.Year, Make: acc.Vehicle.Make, Model: acc.Vehicle.Model}, "vehicle.delete", "%s with %s", onVehicle(acc.Vehicle), records)
	w.WriteHeader(http.StatusNoContent)
}
