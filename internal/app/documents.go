package app

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
	"time"

	"github.com/Drivestead/drivestead/internal/db/store"
	"github.com/Drivestead/drivestead/internal/httpx"
	"github.com/Drivestead/drivestead/internal/reminders"
)

// Vehicle documents: registration, insurance card, inspection and similar,
// each with optional expiry date and up to maxDocumentFiles files.

const maxDocumentFiles = 4

var documentTypes = []string{"registration", "insurance", "inspection", "emissions", "title", "warranty", "other"}

// Access follows the vehicle (see access.go): anyone who can see a vehicle
// can list, view, download and save its documents offline; only the owner
// can add, change or delete them. Document rows always carry the vehicle
// owner's user ID.

func (s *Server) documentRef(ctx context.Context, id int64) (recordRef, error) {
	d, err := s.db.R.GetDocumentByID(ctx, id)
	return recordRef{VehicleID: d.VehicleID, OwnerID: d.UserID}, err
}

func (s *Server) documentFileRef(ctx context.Context, id int64) (recordRef, error) {
	f, err := s.db.R.GetDocumentFileByID(ctx, id)
	return recordRef{VehicleID: f.VehicleID, OwnerID: f.UserID}, err
}

// requireDocument checks the caller's access to a document and loads it.
// On failure it writes the response.
func (s *Server) requireDocument(w http.ResponseWriter, r *http.Request, id int64, need recordNeed) (store.Document, vehicleAccess, bool) {
	ref, err := s.documentRef(r.Context(), id)
	acc, ok := s.requireRecord(w, r, ref, err, need)
	if !ok {
		return store.Document{}, acc, false
	}
	d, err := s.db.R.GetDocumentByID(r.Context(), id)
	if err != nil {
		s.dbErr(w, r, err)
		return store.Document{}, acc, false
	}
	return d, acc, true
}

func (s *Server) requireDocumentFile(w http.ResponseWriter, r *http.Request, id int64, need recordNeed) (store.GetDocumentFileByIDRow, vehicleAccess, bool) {
	ref, err := s.documentFileRef(r.Context(), id)
	acc, ok := s.requireRecord(w, r, ref, err, need)
	if !ok {
		return store.GetDocumentFileByIDRow{}, acc, false
	}
	f, err := s.db.R.GetDocumentFileByID(r.Context(), id)
	if err != nil {
		s.dbErr(w, r, err)
		return f, acc, false
	}
	return f, acc, true
}

type documentFileDTO struct {
	ID           int64   `json:"id"`
	DocumentID   int64   `json:"document_id"`
	MimeType     string  `json:"mime_type"`
	OriginalName *string `json:"original_name"`
	SizeBytes    int64   `json:"size_bytes"`
	Sha256       string  `json:"sha256"`
	Width        *int64  `json:"width"`
	Height       *int64  `json:"height"`
	HasThumb     bool    `json:"has_thumb"`
	CreatedAt    int64   `json:"created_at"`
}

func toDocumentFileDTO(f store.DocumentFile) documentFileDTO {
	return documentFileDTO{ID: f.ID, DocumentID: f.DocumentID, MimeType: f.MimeType, OriginalName: f.OriginalName,
		SizeBytes: f.SizeBytes, Sha256: f.Sha256, Width: f.Width, Height: f.Height, HasThumb: f.HasThumb == 1,
		CreatedAt: f.CreatedAt}
}

type documentDTO struct {
	ID            int64             `json:"id"`
	VehicleID     int64             `json:"vehicle_id"`
	VehicleName   string            `json:"vehicle_name"`
	DocType       string            `json:"doc_type"`
	Label         *string           `json:"label"`
	Number        *string           `json:"number"`
	Issuer        *string           `json:"issuer"`
	IssuedOn      *string           `json:"issued_on"`
	ExpiresOn     *string           `json:"expires_on"`
	RemindDays    *int64            `json:"remind_days"`
	Notes         *string           `json:"notes"`
	Status        string            `json:"status"`         // ok | upcoming | due (expires today) | overdue (expired)
	DaysRemaining *int              `json:"days_remaining"` // nil without an expiry date
	CanEdit       bool              `json:"can_edit"`
	Files         []documentFileDTO `json:"files"`
	CreatedAt     int64             `json:"created_at"`
	UpdatedAt     int64             `json:"updated_at"`
}

// documentStatus classifies a document's expiry. A document is valid through
// its expiry date: that day is "due" (expires today), the day after is
// "overdue" (expired). The lead window is the per-document override or the
// user's reminder lead days.
func documentStatus(d store.Document, leadDays int64, today time.Time) reminders.Result {
	res := reminders.Result{Status: reminders.StatusOK}
	if d.ExpiresOn == nil {
		return res
	}
	t, err := reminders.ParseDate(*d.ExpiresOn)
	if err != nil {
		return res
	}
	if d.RemindDays != nil {
		leadDays = *d.RemindDays
	}
	return reminders.Evaluate(reminders.Input{Mode: reminders.ModeDate, DueDate: &t, Today: today},
		reminders.Thresholds{LeadDays: int(leadDays)})
}

func (s *Server) toDocumentDTO(ctx context.Context, d store.Document, acc vehicleAccess, viewer store.User) (documentDTO, error) {
	files, err := s.db.R.ListDocumentFiles(ctx, d.ID)
	if err != nil {
		return documentDTO{}, err
	}
	res := documentStatus(d, viewer.ReminderLeadDays, reminders.Today(s.now(), viewer.Timezone))
	out := documentDTO{ID: d.ID, VehicleID: d.VehicleID, VehicleName: vehicleName(acc.Vehicle), DocType: d.DocType,
		Label: d.Label, Number: d.Number, Issuer: d.Issuer, IssuedOn: d.IssuedOn, ExpiresOn: d.ExpiresOn,
		RemindDays: d.RemindDays, Notes: d.Notes, Status: res.Status, DaysRemaining: res.DaysRemaining,
		CanEdit: acc.IsOwner(), Files: make([]documentFileDTO, 0, len(files)),
		CreatedAt: d.CreatedAt, UpdatedAt: d.UpdatedAt}
	for _, f := range files {
		out.Files = append(out.Files, toDocumentFileDTO(f))
	}
	return out, nil
}

// vehicleDocuments builds the DTOs of one vehicle's documents.
func (s *Server) vehicleDocuments(ctx context.Context, acc vehicleAccess, viewer store.User) ([]documentDTO, error) {
	rows, err := s.db.R.ListVehicleDocuments(ctx, store.ListVehicleDocumentsParams{VehicleID: acc.Vehicle.ID, UserID: acc.OwnerID()})
	if err != nil {
		return nil, err
	}
	out := make([]documentDTO, 0, len(rows))
	for _, d := range rows {
		dto, err := s.toDocumentDTO(ctx, d, acc, viewer)
		if err != nil {
			return nil, err
		}
		out = append(out, dto)
	}
	return out, nil
}

func (s *Server) handleListVehicleDocuments(w http.ResponseWriter, r *http.Request) {
	vehicleID, ok := pathID(r, "id")
	if !ok {
		notFound(w)
		return
	}
	acc, ok := s.requireVehicle(w, r, vehicleID, levelView)
	if !ok {
		return
	}
	out, err := s.vehicleDocuments(r.Context(), acc, principal(r).User)
	if err != nil {
		s.dbErr(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusOK, out)
}

// handleListDocuments lists every document the caller can see, across their
// own and shared vehicles. The PWA also uses it to refresh documents saved
// for offline use: anything missing here (deleted or unshared) is dropped
// from the device.
func (s *Server) handleListDocuments(w http.ResponseWriter, r *http.Request) {
	p := principal(r)
	vehicles, err := s.accessibleVehicles(r.Context(), p.User.ID)
	if err != nil {
		s.dbErr(w, r, err)
		return
	}
	out := []documentDTO{}
	for _, av := range vehicles {
		acc := vehicleAccess{Vehicle: av.Vehicle, Level: av.Level, Caller: p.User.ID}
		docs, err := s.vehicleDocuments(r.Context(), acc, p.User)
		if err != nil {
			s.dbErr(w, r, err)
			return
		}
		out = append(out, docs...)
	}
	httpx.JSON(w, http.StatusOK, out)
}

func (s *Server) handleGetDocument(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r, "id")
	if !ok {
		notFound(w)
		return
	}
	d, acc, ok := s.requireDocument(w, r, id, needRead)
	if !ok {
		return
	}
	dto, err := s.toDocumentDTO(r.Context(), d, acc, principal(r).User)
	if err != nil {
		s.dbErr(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusOK, dto)
}

type documentIn struct {
	DocType    string  `json:"doc_type"`
	Label      *string `json:"label"`
	Number     *string `json:"number"`
	Issuer     *string `json:"issuer"`
	IssuedOn   *string `json:"issued_on"`
	ExpiresOn  *string `json:"expires_on"`
	RemindDays *int64  `json:"remind_days"`
	Notes      *string `json:"notes"`
}

func (in *documentIn) validate() validator {
	v := validator{}
	v.oneOf("doc_type", in.DocType, documentTypes...)
	in.Label = v.text("label", in.Label, 120, false)
	in.Number = v.text("number", in.Number, 80, false)
	in.Issuer = v.text("issuer", in.Issuer, 120, false)
	in.Notes = v.text("notes", in.Notes, 2000, false)
	in.IssuedOn = v.date("issued_on", in.IssuedOn, false)
	in.ExpiresOn = v.date("expires_on", in.ExpiresOn, false)
	v.intRange("remind_days", in.RemindDays, 1, 365)
	if in.IssuedOn != nil && in.ExpiresOn != nil && *in.IssuedOn > *in.ExpiresOn {
		v["expires_on"] = "must be on or after the issue date"
	}
	if in.DocType == "other" && in.Label == nil {
		v["label"] = "give this document a name"
	}
	return v
}

func (s *Server) handleCreateDocument(w http.ResponseWriter, r *http.Request) {
	vehicleID, ok := pathID(r, "id")
	if !ok {
		notFound(w)
		return
	}
	acc, ok := s.requireVehicle(w, r, vehicleID, levelOwner)
	if !ok {
		return
	}
	var in documentIn
	if err := httpx.Decode(w, r, &in); err != nil {
		badRequest(w, err.Error())
		return
	}
	if val := in.validate(); !val.ok() {
		httpx.FieldErrors(w, val)
		return
	}
	d, err := s.db.W.CreateDocument(r.Context(), store.CreateDocumentParams{
		UserID: acc.OwnerID(), VehicleID: acc.Vehicle.ID, DocType: in.DocType, Label: in.Label, Number: in.Number,
		Issuer: in.Issuer, IssuedOn: in.IssuedOn, ExpiresOn: in.ExpiresOn, RemindDays: in.RemindDays,
		Notes: in.Notes, Now: s.unix(),
	})
	if err != nil {
		s.dbErr(w, r, err)
		return
	}
	s.activity(r, &acc.Vehicle, "document.create", "document %d (%s) on %s", d.ID, d.DocType, onVehicle(acc.Vehicle))
	dto, err := s.toDocumentDTO(r.Context(), d, acc, principal(r).User)
	if err != nil {
		s.dbErr(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusCreated, dto)
}

func eqStrPtr(a, b *string) bool { return (a == nil && b == nil) || (a != nil && b != nil && *a == *b) }
func eqIntPtr(a, b *int64) bool  { return (a == nil && b == nil) || (a != nil && b != nil && *a == *b) }

func (s *Server) handleUpdateDocument(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r, "id")
	if !ok {
		notFound(w)
		return
	}
	d, acc, ok := s.requireDocument(w, r, id, needOwner)
	if !ok {
		return
	}
	var in documentIn
	if err := httpx.Decode(w, r, &in); err != nil {
		badRequest(w, err.Error())
		return
	}
	if val := in.validate(); !val.ok() {
		httpx.FieldErrors(w, val)
		return
	}
	// A new expiry date (a renewal) or reminder window starts a fresh
	// notice cycle; other edits keep the record of what was already sent.
	lastState, lastAt := d.LastNotifiedState, d.LastNotifiedAt
	renewed := !eqStrPtr(d.ExpiresOn, in.ExpiresOn) || !eqIntPtr(d.RemindDays, in.RemindDays)
	if renewed {
		lastState, lastAt = nil, nil
	}
	d, err := s.db.W.UpdateDocument(r.Context(), store.UpdateDocumentParams{
		DocType: in.DocType, Label: in.Label, Number: in.Number, Issuer: in.Issuer, IssuedOn: in.IssuedOn,
		ExpiresOn: in.ExpiresOn, RemindDays: in.RemindDays, Notes: in.Notes, LastNotifiedState: lastState,
		LastNotifiedAt: lastAt, Now: s.unix(), ID: d.ID, UserID: acc.OwnerID(),
	})
	if err != nil {
		s.dbErr(w, r, err)
		return
	}
	s.activity(r, &acc.Vehicle, "document.update", "document %d (%s) on %s", d.ID, d.DocType, onVehicle(acc.Vehicle))
	if renewed {
		if err := s.db.W.SetDocumentEmailNotified(r.Context(), store.SetDocumentEmailNotifiedParams{ID: d.ID}); err != nil {
			s.dbErr(w, r, err)
			return
		}
	}
	dto, err := s.toDocumentDTO(r.Context(), d, acc, principal(r).User)
	if err != nil {
		s.dbErr(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusOK, dto)
}

func (s *Server) handleDeleteDocument(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r, "id")
	if !ok {
		notFound(w)
		return
	}
	d, acc, ok := s.requireDocument(w, r, id, needOwner)
	if !ok {
		return
	}
	// Collect files first: the cascade removes rows, not files.
	files, err := s.db.R.ListDocumentFiles(r.Context(), d.ID)
	if err != nil {
		s.dbErr(w, r, err)
		return
	}
	n, err := s.db.W.DeleteDocument(r.Context(), store.DeleteDocumentParams{ID: d.ID, UserID: acc.OwnerID()})
	if err != nil {
		s.dbErr(w, r, err)
		return
	}
	if n == 0 {
		notFound(w)
		return
	}
	for _, f := range files {
		s.removeFiles(f.StorageKey)
	}
	s.activity(r, &acc.Vehicle, "document.delete", "document %d (%s) with %d files on %s", d.ID, d.DocType, len(files), onVehicle(acc.Vehicle))
	w.WriteHeader(http.StatusNoContent)
}

// handleUploadDocumentFile adds one photo or PDF (multipart field "file")
// to a document, through the same hardened pipeline as attachments.
func (s *Server) handleUploadDocumentFile(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r, "id")
	if !ok {
		notFound(w)
		return
	}
	d, acc, ok := s.requireDocument(w, r, id, needOwner)
	if !ok {
		return
	}
	// Cheap early check so a full document doesn't cost an image decode;
	// the insert re-checks atomically.
	if files, err := s.db.R.ListDocumentFiles(r.Context(), d.ID); err == nil && len(files) >= maxDocumentFiles {
		httpx.FieldErrors(w, map[string]string{"file": "a document can have at most 4 files"})
		return
	}
	form, ok := s.readUpload(w, r)
	if !ok {
		return
	}
	res, ok := s.processUpload(r.Context(), w, form.raw)
	if !ok {
		return
	}
	s.storageMu.Lock()
	defer s.storageMu.Unlock()
	if msg, err := s.storageRefusal(r.Context(), acc.OwnerID(), res); err != nil {
		s.dbErr(w, r, err)
		return
	} else if msg != "" {
		httpx.FieldErrors(w, map[string]string{"file": msg})
		return
	}
	sf, err := s.storeProcessed(res)
	if err != nil {
		s.log.Error("write upload", "err", err)
		httpx.Error(w, http.StatusInternalServerError, "could not store file")
		return
	}
	f, err := s.db.W.CreateDocumentFile(r.Context(), store.CreateDocumentFileParams{
		DocumentID: d.ID, UserID: acc.OwnerID(), StorageKey: sf.key, MimeType: sf.mime,
		OriginalName: strPtrOrNil(form.origName), SizeBytes: sf.size, Sha256: sf.sha256, Width: sf.width,
		Height: sf.height, HasThumb: sf.hasThumb, Now: s.unix(), MaxFiles: maxDocumentFiles,
	})
	if err != nil {
		s.removeFiles(sf.key)
		if errors.Is(err, sql.ErrNoRows) {
			httpx.FieldErrors(w, map[string]string{"file": "a document can have at most 4 files"})
			return
		}
		s.dbErr(w, r, err)
		return
	}
	s.activity(r, &acc.Vehicle, "document_file.add", "file %d, document %d on %s", f.ID, d.ID, onVehicle(acc.Vehicle))
	httpx.JSON(w, http.StatusCreated, toDocumentFileDTO(f))
}

func (s *Server) handleServeDocumentFile(thumb bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id, ok := pathID(r, "id")
		if !ok {
			notFound(w)
			return
		}
		f, _, ok := s.requireDocumentFile(w, r, id, needRead)
		if !ok {
			return
		}
		if thumb && f.HasThumb == 0 {
			notFound(w)
			return
		}
		// no-store: identity documents never go into the browser's HTTP
		// cache. Offline copies are an explicit per-document opt-in that the
		// app manages (and wipes) itself.
		s.serveStoredFile(w, r, f.StorageKey, f.MimeType, f.OriginalName, thumb, "no-store", "document_file_id", f.ID)
	}
}

func (s *Server) handleDeleteDocumentFile(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r, "id")
	if !ok {
		notFound(w)
		return
	}
	f, acc, ok := s.requireDocumentFile(w, r, id, needOwner)
	if !ok {
		return
	}
	n, err := s.db.W.DeleteDocumentFile(r.Context(), store.DeleteDocumentFileParams{ID: f.ID, UserID: acc.OwnerID()})
	if err != nil {
		s.dbErr(w, r, err)
		return
	}
	if n == 0 {
		notFound(w)
		return
	}
	s.removeFiles(f.StorageKey)
	s.activity(r, &acc.Vehicle, "document_file.delete", "file %d, document %d on %s", f.ID, f.DocumentID, onVehicle(acc.Vehicle))
	w.WriteHeader(http.StatusNoContent)
}
