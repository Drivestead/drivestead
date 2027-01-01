package app

import (
	"net/http"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/Drivestead/drivestead/internal/db/store"
	"github.com/Drivestead/drivestead/internal/httpx"
	"github.com/Drivestead/drivestead/internal/reminders"
)

// Search across every vehicle the caller can see. It reads through the same
// access-scoped queries as the lists and matches in memory, which needs no
// index or schema change and is quick at the size of a personal log.

const (
	searchMinRunes   = 2
	searchMaxRunes   = 100
	searchMaxWords   = 8
	searchMaxResults = 50
	snippetRunes     = 120
)

type searchResult struct {
	Type        string `json:"type"` // vehicle | service | upgrade | expense | fuel | reminder | warranty | document | issue
	ID          int64  `json:"id"`
	VehicleID   int64  `json:"vehicle_id"`
	VehicleName string `json:"vehicle_name"`
	Title       string `json:"title"`
	Detail      string `json:"detail"` // the text that matched, shortened
	Date        string `json:"date"`   // YYYY-MM-DD, or empty
}

type searchResponse struct {
	Results []searchResult `json:"results"`
	Total   int            `json:"total"`
}

// searcher collects the records that contain every word.
type searcher struct {
	words    []string
	vehicles map[int64]store.Vehicle
	found    []searchResult
}

// add keeps r if each word appears in at least one of the fields (the title
// included). Detail is taken from the first field that holds a word the
// title doesn't.
func (q *searcher) add(r searchResult, fields ...string) {
	v, ok := q.vehicles[r.VehicleID]
	if !ok {
		return
	}
	title := strings.ToLower(r.Title)
	all := title + "\n" + strings.ToLower(strings.Join(fields, "\n"))
	for _, w := range q.words {
		if !strings.Contains(all, w) {
			return
		}
	}
	for _, w := range q.words {
		if strings.Contains(title, w) {
			continue
		}
		for _, f := range fields {
			if strings.Contains(strings.ToLower(f), w) {
				r.Detail = snippet(f, w)
				break
			}
		}
		break
	}
	r.VehicleName = vehicleName(v)
	q.found = append(q.found, r)
}

// snippet returns one line of up to snippetRunes characters of s around the
// first occurrence of word (which is lower case).
func snippet(s, word string) string {
	s = strings.Join(strings.Fields(s), " ")
	runes := []rune(s)
	if len(runes) <= snippetRunes {
		return s
	}
	lower := strings.ToLower(s)
	start := 0
	if i := strings.Index(lower, word); i >= 0 {
		start = max(0, utf8.RuneCountInString(lower[:i])-snippetRunes/3)
	}
	start = min(start, len(runes)-snippetRunes)
	out := string(runes[start : start+snippetRunes])
	if start > 0 {
		out = "…" + out
	}
	if start+snippetRunes < len(runes) {
		out += "…"
	}
	return out
}

func (s *Server) handleSearch(w http.ResponseWriter, r *http.Request) {
	text := strings.TrimSpace(r.URL.Query().Get("q"))
	if n := utf8.RuneCountInString(text); n < searchMinRunes || n > searchMaxRunes {
		badRequest(w, "enter 2 to 100 characters to search for")
		return
	}
	q := &searcher{words: strings.Fields(strings.ToLower(text)), vehicles: map[int64]store.Vehicle{}}
	if len(q.words) > searchMaxWords {
		badRequest(w, "search for at most 8 words")
		return
	}
	if err := s.search(r, q); err != nil {
		s.dbErr(w, r, err)
		return
	}
	// Newest first; vehicles and other undated records lead.
	slices.SortStableFunc(q.found, func(a, b searchResult) int {
		if (a.Date == "") != (b.Date == "") {
			if a.Date == "" {
				return -1
			}
			return 1
		}
		return strings.Compare(b.Date, a.Date)
	})
	out := searchResponse{Results: q.found[:min(len(q.found), searchMaxResults)], Total: len(q.found)}
	if out.Results == nil {
		out.Results = []searchResult{}
	}
	httpx.JSON(w, http.StatusOK, out)
}

// search reads each kind of record. Every query is limited to the vehicles
// the caller can reach, and private expenses stay with the owner.
func (s *Server) search(r *http.Request, q *searcher) error {
	ctx, userID := r.Context(), uid(r)
	vehicles, err := s.accessibleVehicles(ctx, userID)
	if err != nil {
		return err
	}
	for _, av := range vehicles {
		v := av.Vehicle
		q.vehicles[v.ID] = v
		q.add(searchResult{Type: "vehicle", ID: v.ID, VehicleID: v.ID, Title: vehicleName(v)},
			sp(v.Trim), sp(v.Plate), sp(v.Vin), sp(v.Notes))
	}

	parts, err := s.db.R.ListAccessibleServiceParts(ctx, userID)
	if err != nil {
		return err
	}
	partText := map[int64][]string{}
	for _, p := range parts {
		partText[p.ServiceRecordID] = append(partText[p.ServiceRecordID],
			strings.Join(strings.Fields(sp(p.Brand)+" "+p.Name+" "+sp(p.PartNumber)), " "))
	}
	services, err := s.db.R.ListAccessibleServiceRecords(ctx, userID)
	if err != nil {
		return err
	}
	for _, x := range services {
		repair := ""
		if x.IsRepair == 1 {
			repair = "repair"
		}
		q.add(searchResult{Type: "service", ID: x.ID, VehicleID: x.VehicleID, Title: x.TypeName, Date: x.ServiceDate},
			append(partText[x.ID], sp(x.ShopName), sp(x.Notes), repair)...)
	}

	upgrades, err := s.db.R.ListAccessibleUpgrades(ctx, userID)
	if err != nil {
		return err
	}
	for _, x := range upgrades {
		q.add(searchResult{Type: "upgrade", ID: x.ID, VehicleID: x.VehicleID, Title: x.Name, Date: sp(x.InstallDate)},
			x.Category, strings.TrimSpace(sp(x.Brand)+" "+sp(x.PartNumber)), sp(x.Notes))
	}

	expenses, err := s.db.R.ListAccessibleExpenses(ctx, userID)
	if err != nil {
		return err
	}
	for _, x := range expenses {
		q.add(searchResult{Type: "expense", ID: x.ID, VehicleID: x.VehicleID, Title: x.CategoryName, Date: x.ExpenseDate},
			sp(x.Vendor), sp(x.Notes))
	}

	fills, err := s.db.R.ListAccessibleFuelLogs(ctx, userID)
	if err != nil {
		return err
	}
	for _, x := range fills {
		// filled_at is in UTC; the date shown is the user's.
		q.add(searchResult{Type: "fuel", ID: x.ID, VehicleID: x.VehicleID, Title: "Fill-up",
			Date: reminders.Today(time.Unix(x.FilledAt, 0), principal(r).User.Timezone).Format(time.DateOnly)},
			sp(x.Station), sp(x.FuelGrade), sp(x.Notes))
	}

	rems, err := s.db.R.ListAccessibleReminders(ctx, userID)
	if err != nil {
		return err
	}
	for _, x := range rems {
		q.add(searchResult{Type: "reminder", ID: x.ID, VehicleID: x.VehicleID, Title: x.Title, Date: sp(x.DueDate)},
			sp(x.Notes))
	}

	warranties, err := s.db.R.ListAccessibleWarranties(ctx, userID)
	if err != nil {
		return err
	}
	for _, x := range warranties {
		m := x.Warranty
		q.add(searchResult{Type: "warranty", ID: m.ID, VehicleID: m.VehicleID, Title: m.Name, Date: sp(m.EndDate)},
			"warranty", x.RecordName, sp(m.Notes))
	}

	issues, err := s.db.R.ListAccessibleIssues(ctx, userID)
	if err != nil {
		return err
	}
	for _, x := range issues {
		q.add(searchResult{Type: "issue", ID: x.Issue.ID, VehicleID: x.Issue.VehicleID, Title: x.Issue.Title, Date: x.Issue.NoticedOn},
			"issue", sp(x.Issue.Notes))
	}

	for _, av := range vehicles {
		docs, err := s.db.R.ListVehicleDocuments(ctx, store.ListVehicleDocumentsParams{VehicleID: av.Vehicle.ID, UserID: av.Vehicle.UserID})
		if err != nil {
			return err
		}
		for _, d := range docs {
			title := sp(d.Label)
			if title == "" && d.DocType != "" {
				title = strings.ToUpper(d.DocType[:1]) + d.DocType[1:]
			}
			q.add(searchResult{Type: "document", ID: d.ID, VehicleID: d.VehicleID, Title: title, Date: sp(d.ExpiresOn)},
				d.DocType, sp(d.Issuer), sp(d.Number), sp(d.Notes))
		}
	}
	return nil
}
