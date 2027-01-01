package app

import (
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"github.com/Drivestead/drivestead/internal/db/store"
	"github.com/Drivestead/drivestead/internal/httpx"
	"github.com/Drivestead/drivestead/internal/media"
)

type attachmentDTO struct {
	ID              int64   `json:"id"`
	VehicleID       int64   `json:"vehicle_id"`
	ServiceRecordID *int64  `json:"service_record_id"`
	UpgradeID       *int64  `json:"upgrade_id"`
	ExpenseID       *int64  `json:"expense_id"`
	FuelLogID       *int64  `json:"fuel_log_id"`
	IssueID         *int64  `json:"issue_id"`
	Kind            string  `json:"kind"`
	MimeType        string  `json:"mime_type"`
	OriginalName    *string `json:"original_name"`
	SizeBytes       int64   `json:"size_bytes"`
	Width           *int64  `json:"width"`
	Height          *int64  `json:"height"`
	HasThumb        bool    `json:"has_thumb"`
	IsCover         bool    `json:"is_cover"`
	CreatedAt       int64   `json:"created_at"`
	loggedBy
}

func toAttachmentDTO(a store.Attachment) attachmentDTO {
	return attachmentDTO{ID: a.ID, VehicleID: a.VehicleID, ServiceRecordID: a.ServiceRecordID, UpgradeID: a.UpgradeID,
		ExpenseID: a.ExpenseID, FuelLogID: a.FuelLogID, IssueID: a.IssueID,
		Kind: a.Kind, MimeType: a.MimeType, OriginalName: a.OriginalName, SizeBytes: a.SizeBytes, Width: a.Width,
		Height: a.Height, HasThumb: a.HasThumb == 1, IsCover: a.IsCover == 1, CreatedAt: a.CreatedAt}
}

var storageKeyRe = regexp.MustCompile(`^[0-9a-f]{32}$`)

// filePath maps a storage key to its on-disk path. Keys are generated
// server-side and validated, so user input never reaches the path.
func (s *Server) filePath(key string, thumb bool) (string, error) {
	if !storageKeyRe.MatchString(key) {
		return "", errors.New("invalid storage key")
	}
	name := key
	if thumb {
		name += ".thumb.jpg"
	}
	return filepath.Join(s.cfg.UploadsDir(), key[:2], name), nil
}

func (s *Server) removeFiles(key string) {
	for _, thumb := range []bool{false, true} {
		if p, err := s.filePath(key, thumb); err == nil {
			if err := os.Remove(p); err != nil && !errors.Is(err, os.ErrNotExist) {
				s.log.Warn("remove upload", "err", err)
			}
		}
	}
}

func writeFileAtomic(path string, data []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(path), ".upload-*")
	if err != nil {
		return err
	}
	tmp := f.Name()
	_, werr := f.Write(data)
	serr := f.Sync()
	cerr := f.Close()
	if err := errors.Join(werr, serr, cerr); err != nil {
		os.Remove(tmp)
		return err
	}
	if err := os.Chmod(tmp, 0o600); err != nil {
		os.Remove(tmp)
		return err
	}
	return os.Rename(tmp, path)
}

// handleUpload accepts one file per request (multipart field "file").
// Other fields: kind (photo|receipt), and at most one of service_record_id,
// upgrade_id, expense_id, fuel_log_id or issue_id.
func (s *Server) handleUpload(w http.ResponseWriter, r *http.Request) {
	vehicleID, ok := pathID(r, "id")
	if !ok {
		notFound(w)
		return
	}
	acc, ok := s.requireVehicle(w, r, vehicleID, levelLog)
	if !ok {
		return
	}
	userID := acc.OwnerID() // files on a shared vehicle belong to its owner
	caller := uid(r)
	form, ok := s.readUpload(w, r, "kind", "service_record_id", "upgrade_id", "expense_id", "fuel_log_id", "issue_id")
	if !ok {
		return
	}
	kind := form.fields["kind"]
	var svcID, upgID, expID, fuelID, issueID *int64
	for _, name := range []string{"service_record_id", "upgrade_id", "expense_id", "fuel_log_id", "issue_id"} {
		val := form.fields[name]
		if val == "" {
			continue
		}
		n, err := strconv.ParseInt(val, 10, 64)
		if err != nil || n <= 0 {
			badRequest(w, "invalid "+name)
			return
		}
		switch name {
		case "service_record_id":
			svcID = &n
		case "upgrade_id":
			upgID = &n
		case "fuel_log_id":
			fuelID = &n
		case "issue_id":
			issueID = &n
		default:
			expID = &n
		}
	}
	if kind != "photo" && kind != "receipt" {
		httpx.FieldErrors(w, map[string]string{"kind": "must be photo or receipt"})
		return
	}
	links := 0
	for _, l := range []*int64{svcID, upgID, expID, fuelID, issueID} {
		if l != nil {
			links++
		}
	}
	if links > 1 {
		badRequest(w, "attach to one record only")
		return
	}
	// Shared users with log access may only attach files to service records,
	// expenses, fill-ups and issues they logged themselves; vehicle photos and upgrades stay
	// with the owner.
	if !acc.IsOwner() {
		var ref recordRef
		var err error
		switch {
		case upgID != nil || (svcID == nil && expID == nil && fuelID == nil && issueID == nil):
			forbidLevel(w, acc.Level, levelOwner)
			return
		case svcID != nil:
			ref, err = s.serviceRef(r.Context(), *svcID)
		case fuelID != nil:
			ref, err = s.fuelRef(r.Context(), *fuelID)
		case issueID != nil:
			ref, err = s.issueRef(r.Context(), *issueID)
		default:
			ref, err = s.expenseRef(r.Context(), *expID)
		}
		if err != nil || ref.VehicleID != vehicleID || ref.OwnerOnly {
			notFound(w)
			return
		}
		if !acc.canChange(ref.CreatedBy) {
			httpx.ErrorCode(w, http.StatusForbidden, "vehicle_access", "you can only attach files to entries you logged")
			return
		}
	}
	// Ownership of linked records (the composite FKs enforce it too).
	if svcID != nil {
		rec, err := s.db.R.GetServiceRecord(r.Context(), store.GetServiceRecordParams{ID: *svcID, UserID: userID})
		if err != nil || rec.VehicleID != vehicleID {
			notFound(w)
			return
		}
	}
	if upgID != nil {
		u, err := s.db.R.GetUpgrade(r.Context(), store.GetUpgradeParams{ID: *upgID, UserID: userID})
		if err != nil || u.VehicleID != vehicleID {
			notFound(w)
			return
		}
	}

	// Fill-up links have no composite FK (migration 0014 could only add a
	// column), so this check is the only guard that the fill-up is on this
	// vehicle. Keep it.
	if fuelID != nil {
		fl, err := s.db.R.GetFuelLog(r.Context(), store.GetFuelLogParams{ID: *fuelID, UserID: userID})
		if err != nil || fl.VehicleID != vehicleID {
			notFound(w)
			return
		}
	}

	if issueID != nil {
		x, err := s.db.R.GetIssue(r.Context(), store.GetIssueParams{ID: *issueID, UserID: userID})
		if err != nil || x.VehicleID != vehicleID {
			notFound(w)
			return
		}
	}

	if expID != nil {
		e, err := s.db.R.GetExpense(r.Context(), *expID)
		if err != nil || e.UserID != userID || e.VehicleID != vehicleID {
			notFound(w)
			return
		}
	}

	res, ok := s.processUpload(r.Context(), w, form.raw)
	if !ok {
		return
	}
	if res.Mime == media.MimePDF && kind == "photo" {
		httpx.FieldErrors(w, map[string]string{"file": "photos must be images; upload PDFs as receipts"})
		return
	}
	s.storageMu.Lock()
	defer s.storageMu.Unlock()
	if msg, err := s.storageRefusal(r.Context(), userID, res); err != nil {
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
	a, err := s.db.W.CreateAttachment(r.Context(), store.CreateAttachmentParams{
		UserID: userID, VehicleID: vehicleID, ServiceRecordID: svcID, UpgradeID: upgID, ExpenseID: expID, FuelLogID: fuelID, IssueID: issueID, Kind: kind,
		StorageKey: sf.key, MimeType: sf.mime, OriginalName: strPtrOrNil(form.origName), SizeBytes: sf.size,
		Sha256: sf.sha256, Width: sf.width, Height: sf.height, HasThumb: sf.hasThumb,
		CreatedBy: &caller, Now: s.unix(),
	})
	if err != nil {
		s.removeFiles(sf.key)
		s.dbErr(w, r, err)
		return
	}
	s.activity(r, &acc.Vehicle, a.Kind+".add", "%s %d on %s", a.Kind, a.ID, onVehicle(acc.Vehicle))
	// A vehicle without a cover takes its own photo as one. The upload stands
	// either way, so a failure here is only logged.
	if n, err := s.db.W.SetFirstCover(r.Context(), store.SetFirstCoverParams{ID: a.ID, UserID: userID}); err != nil {
		s.log.Warn("set first cover", "attachment", a.ID, "err", err)
	} else if n == 1 {
		a.IsCover = 1
	}
	d := toAttachmentDTO(a)
	d.loggedBy = s.newNameCache(r.Context()).loggedBy(acc, a.CreatedBy)
	httpx.JSON(w, http.StatusCreated, d)
}

// sanitizeFilename keeps a display-only name: base name, no control or
// quote characters, bounded length.
func sanitizeFilename(n string) string {
	n = filepath.Base(strings.ReplaceAll(n, "\\", "/"))
	n = strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f || strings.ContainsRune(`"<>|:*?/\`, r) {
			return -1
		}
		return r
	}, n)
	if n == "." || n == ".." {
		n = ""
	}
	if len(n) > 120 {
		n = n[:120]
	}
	return n
}

func (s *Server) handleListAttachments(w http.ResponseWriter, r *http.Request) {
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
	var rows []store.Attachment
	var err error
	q := r.URL.Query()
	switch {
	case q.Get("service_record_id") != "":
		id, perr := strconv.ParseInt(q.Get("service_record_id"), 10, 64)
		if perr != nil {
			badRequest(w, "invalid service_record_id")
			return
		}
		rows, err = s.db.R.ListServiceAttachments(r.Context(), store.ListServiceAttachmentsParams{ServiceRecordID: &id, UserID: userID})
	case q.Get("upgrade_id") != "":
		id, perr := strconv.ParseInt(q.Get("upgrade_id"), 10, 64)
		if perr != nil {
			badRequest(w, "invalid upgrade_id")
			return
		}
		rows, err = s.db.R.ListUpgradeAttachments(r.Context(), store.ListUpgradeAttachmentsParams{UpgradeID: &id, UserID: userID})
	case q.Get("fuel_log_id") != "":
		id, perr := strconv.ParseInt(q.Get("fuel_log_id"), 10, 64)
		if perr != nil {
			badRequest(w, "invalid fuel_log_id")
			return
		}
		rows, err = s.db.R.ListFuelAttachments(r.Context(), store.ListFuelAttachmentsParams{FuelLogID: &id, UserID: userID})
	case q.Get("issue_id") != "":
		id, perr := strconv.ParseInt(q.Get("issue_id"), 10, 64)
		if perr != nil {
			badRequest(w, "invalid issue_id")
			return
		}
		rows, err = s.db.R.ListIssueAttachments(r.Context(), store.ListIssueAttachmentsParams{IssueID: &id, UserID: userID})
	case q.Get("expense_id") != "":
		id, perr := strconv.ParseInt(q.Get("expense_id"), 10, 64)
		if perr != nil {
			badRequest(w, "invalid expense_id")
			return
		}
		rows, err = s.db.R.ListExpenseAttachments(r.Context(), store.ListExpenseAttachmentsParams{ExpenseID: &id, UserID: userID})
	default:
		rows, err = s.db.R.ListVehicleAttachments(r.Context(), store.ListVehicleAttachmentsParams{VehicleID: vehicleID, UserID: userID})
	}
	if err != nil {
		s.dbErr(w, r, err)
		return
	}
	// Receipts on private expenses are the owner's alone.
	private := map[int64]bool{}
	if !acc.IsOwner() {
		ids, err := s.db.R.PrivateExpenseIDs(r.Context(), store.PrivateExpenseIDsParams{VehicleID: vehicleID, UserID: userID})
		if err != nil {
			s.dbErr(w, r, err)
			return
		}
		for _, id := range ids {
			private[id] = true
		}
	}
	names := s.newNameCache(r.Context())
	out := make([]attachmentDTO, 0, len(rows))
	for _, a := range rows {
		if a.VehicleID == vehicleID && (a.ExpenseID == nil || !private[*a.ExpenseID]) {
			d := toAttachmentDTO(a)
			d.loggedBy = names.loggedBy(acc, a.CreatedBy)
			out = append(out, d)
		}
	}
	httpx.JSON(w, http.StatusOK, out)
}

func (s *Server) handleServeAttachment(thumb bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id, ok := pathID(r, "id")
		if !ok {
			notFound(w)
			return
		}
		ref, err := s.attachmentRef(r.Context(), id)
		acc, ok := s.requireRecord(w, r, ref, err, needRead)
		if !ok {
			return
		}
		a, err := s.db.R.GetAttachment(r.Context(), store.GetAttachmentParams{ID: id, UserID: acc.OwnerID()})
		if err != nil {
			s.dbErr(w, r, err)
			return
		}
		if thumb && a.HasThumb == 0 {
			notFound(w)
			return
		}
		// Attachment IDs are SQLite rowids (no AUTOINCREMENT), so deleting the
		// newest attachment lets the next upload reuse its ID and URL. A
		// max-age would let the browser keep showing the old image under the
		// new URL, so revalidate on every use against an ETag that follows the
		// stored bytes: unchanged costs a 304, a reused ID gets the new image.
		etag := a.Sha256
		if thumb {
			etag += "-thumb"
		}
		w.Header().Set("ETag", `"`+etag+`"`)
		s.serveStoredFile(w, r, a.StorageKey, a.MimeType, a.OriginalName, thumb, "private, no-cache", "attachment_id", a.ID)
	}
}

func (s *Server) handleDeleteAttachment(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r, "id")
	if !ok {
		notFound(w)
		return
	}
	ref, err := s.attachmentRef(r.Context(), id)
	acc, ok := s.requireRecord(w, r, ref, err, needChange)
	if !ok {
		return
	}
	a, err := s.db.R.GetAttachment(r.Context(), store.GetAttachmentParams{ID: id, UserID: acc.OwnerID()})
	if err != nil {
		s.dbErr(w, r, err)
		return
	}
	if _, err := s.db.W.DeleteAttachment(r.Context(), store.DeleteAttachmentParams{ID: id, UserID: acc.OwnerID()}); err != nil {
		s.dbErr(w, r, err)
		return
	}
	s.removeFiles(a.StorageKey)
	s.activity(r, &acc.Vehicle, a.Kind+".delete", "%s %d on %s", a.Kind, a.ID, onVehicle(acc.Vehicle))
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleSetCover(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r, "id")
	if !ok {
		notFound(w)
		return
	}
	ref, err := s.attachmentRef(r.Context(), id)
	acc, ok := s.requireRecord(w, r, ref, err, needOwner)
	if !ok {
		return
	}
	userID := acc.OwnerID()
	a, err := s.db.R.GetAttachment(r.Context(), store.GetAttachmentParams{ID: id, UserID: userID})
	if err != nil {
		s.dbErr(w, r, err)
		return
	}
	if a.Kind != "photo" || a.ServiceRecordID != nil || a.UpgradeID != nil || a.ExpenseID != nil || a.FuelLogID != nil || a.IssueID != nil {
		badRequest(w, "only vehicle photos can be the cover image")
		return
	}
	err = s.db.Tx(r.Context(), func(q *store.Queries) error {
		if err := q.ClearCover(r.Context(), store.ClearCoverParams{VehicleID: a.VehicleID, UserID: userID}); err != nil {
			return err
		}
		_, err := q.SetCover(r.Context(), store.SetCoverParams{ID: id, UserID: userID})
		return err
	})
	if err != nil {
		s.dbErr(w, r, err)
		return
	}
	s.activity(r, &acc.Vehicle, "photo.cover", "photo %d is now the cover of %s", a.ID, onVehicle(acc.Vehicle))
	w.WriteHeader(http.StatusNoContent)
}
