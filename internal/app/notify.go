package app

import (
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/Drivestead/drivestead/internal/brand"
	"github.com/Drivestead/drivestead/internal/db/store"
	"github.com/Drivestead/drivestead/internal/push"
	"github.com/Drivestead/drivestead/internal/reminders"
	"github.com/Drivestead/drivestead/internal/units"
)

func fmtInt(n int64) string { return strconv.FormatInt(n, 10) }

// overdueRepeat is how often an overdue reminder is re-sent.
const overdueRepeat = 7 * 24 * time.Hour

// runReminderNotifications tells each user about scheduled services that
// became upcoming, due or overdue since the last notice, and about vehicle
// documents that are about to expire or have expired: by one email digest,
// by web push to the devices that turned it on, or both. Each item is sent
// once per state change (and weekly while overdue or expired).
func (s *Server) runReminderNotifications(ctx context.Context) {
	emailOn := s.emailConfigured(ctx)
	open, err := s.db.R.ListOpenRemindersAllUsers(ctx)
	if err != nil {
		s.log.Error("reminder notifications: list", "err", err)
		return
	}
	docs, err := s.db.R.ListExpiringDocumentsAllUsers(ctx)
	if err != nil {
		s.log.Error("reminder notifications: list documents", "err", err)
		return
	}
	// Grouped by the vehicle owner (reminders.user_id). Shared users are never
	// emailed: reminder emails go to the owner only, by design.
	warranties, err := s.db.R.ListAllWarranties(ctx)
	if err != nil {
		s.log.Error("reminder notifications: list warranties", "err", err)
		return
	}
	drops, err := s.db.R.ListOwedEconomyAlerts(ctx)
	if err != nil {
		s.log.Error("reminder notifications: list economy alerts", "err", err)
		return
	}
	dropsByUser := map[int64][]store.ListOwedEconomyAlertsRow{}
	for _, d := range drops {
		dropsByUser[d.UserID] = append(dropsByUser[d.UserID], d)
	}
	byUser := map[int64][]store.Reminder{}
	for _, r := range open {
		byUser[r.UserID] = append(byUser[r.UserID], r)
	}
	tiresByUser := map[int64][]int64{}
	if !s.tiresHidden(ctx) {
		on, err := s.db.R.VehiclesWithTiresOn(ctx)
		if err != nil {
			s.log.Error("reminder notifications: list tires", "err", err)
			return
		}
		for _, v := range on {
			tiresByUser[v.UserID] = append(tiresByUser[v.UserID], v.ID)
		}
	}
	docsByUser := map[int64][]store.Document{}
	for _, d := range docs {
		docsByUser[d.UserID] = append(docsByUser[d.UserID], d)
	}
	warrantiesByUser := map[int64][]store.ListAllWarrantiesRow{}
	for _, w := range warranties {
		warrantiesByUser[w.Warranty.UserID] = append(warrantiesByUser[w.Warranty.UserID], w)
	}
	userIDs := make([]int64, 0, len(byUser)+len(docsByUser)+len(warrantiesByUser))
	for id := range byUser {
		userIDs = append(userIDs, id)
	}
	for id := range docsByUser {
		if _, dup := byUser[id]; !dup {
			userIDs = append(userIDs, id)
		}
	}
	for id := range warrantiesByUser {
		userIDs = append(userIDs, id)
	}
	for id := range dropsByUser {
		userIDs = append(userIDs, id)
	}
	for id := range tiresByUser {
		userIDs = append(userIDs, id)
	}
	slices.Sort(userIDs)
	userIDs = slices.Compact(userIDs)
	for _, userID := range userIDs {
		if ctx.Err() != nil {
			return
		}
		u, err := s.db.R.GetUserByID(ctx, userID)
		if err != nil || u.DisabledAt != nil {
			continue
		}
		subs, err := s.db.R.ListUserPush(ctx, u.ID)
		if err != nil {
			s.log.Error("reminder notifications: push subscriptions", "user_id", userID, "err", err)
			continue
		}
		if !emailOn && len(subs) == 0 {
			continue // nothing to send by; leave the items unmarked
		}
		services, err := s.serviceNotices(ctx, u, byUser[userID])
		if err != nil {
			s.log.Error("reminder notifications: evaluate", "user_id", userID, "err", err)
			continue
		}
		worn, err := s.tireNotices(ctx, u, tiresByUser[userID])
		if err != nil {
			s.log.Error("reminder notifications: evaluate tires", "user_id", userID, "err", err)
			continue
		}
		services = append(services, worn...)
		documents, err := s.documentNotices(ctx, u, docsByUser[userID])
		if err != nil {
			s.log.Error("reminder notifications: evaluate documents", "user_id", userID, "err", err)
			continue
		}
		covered, err := s.warrantyNotices(ctx, u, warrantiesByUser[userID])
		if err != nil {
			s.log.Error("reminder notifications: evaluate warranties", "user_id", userID, "err", err)
			continue
		}
		dropped, err := s.economyNotices(ctx, u, dropsByUser[userID])
		if err != nil {
			s.log.Error("reminder notifications: evaluate economy alerts", "user_id", userID, "err", err)
			continue
		}
		if len(services)+len(documents)+len(covered)+len(dropped) == 0 {
			continue
		}
		prefs, err := s.notificationPrefs(ctx, u)
		if err != nil {
			s.log.Error("reminder notifications: preferences", "user_id", userID, "err", err)
			continue
		}
		// What the user wants, limited to what can reach them.
		canEmail := emailOn && u.Email != nil && u.EmailVerifiedAt != nil
		want := func(kind string) alertChannels {
			p := prefs[kind]
			return alertChannels{Email: p.Email && canEmail, Push: p.Push && len(subs) > 0}
		}
		wantService, wantDocument, wantWarranty := want(alertService), want(alertDocument), want(alertWarranty)
		wantEconomy := want(alertEconomy)

		// Each channel sends what it still owes and is marked on its own, so
		// one that fails is retried without repeating the other.
		pushed, emailed := 0, false
		{
			var items []reminderDTO
			var lines, docLines, warrantyLines []string
			for _, n := range services {
				if n.push && wantService.Push {
					items, lines = append(items, n.item), append(lines, n.line)
				}
			}
			for _, n := range documents {
				if n.push && wantDocument.Push {
					docLines = append(docLines, n.line)
				}
			}
			for _, n := range covered {
				if n.push && wantWarranty.Push {
					warrantyLines = append(warrantyLines, n.line)
				}
			}
			var drops []economyNotice
			for _, n := range dropped {
				if n.push && wantEconomy.Push {
					drops = append(drops, n)
				}
			}
			if len(items)+len(docLines)+len(warrantyLines)+len(drops) > 0 {
				pushed = s.sendPush(ctx, subs, pushNotice(items, lines, docLines, warrantyLines, drops))
			}
		}
		{
			var items []reminderDTO
			var lines, docLines, warrantyLines []string
			for _, n := range services {
				if n.email && wantService.Email {
					items, lines = append(items, n.item), append(lines, n.line)
				}
			}
			for _, n := range documents {
				if n.email && wantDocument.Email {
					docLines = append(docLines, n.line)
				}
			}
			for _, n := range covered {
				if n.email && wantWarranty.Email {
					warrantyLines = append(warrantyLines, n.line)
				}
			}
			var drops []economyNotice
			for _, n := range dropped {
				if n.email && wantEconomy.Email {
					drops = append(drops, n)
				}
			}
			if len(items)+len(docLines)+len(warrantyLines)+len(drops) > 0 {
				if err := s.sendReminderEmail(ctx, u, items, lines, docLines, warrantyLines, drops); err != nil {
					s.log.Error("reminder notifications: send", "user_id", userID, "err", err)
				} else {
					emailed = true
				}
			}
		}

		// A channel the user doesn't use for this kind is marked too, so
		// turning it on later doesn't send a burst of stale notices; but not
		// while the other channel still owes the item.
		mark := func(n channels, w alertChannels) (push, email bool) {
			owedPush := w.Push && n.push && pushed == 0
			owedEmail := w.Email && n.email && !emailed
			push = n.push && !owedPush && (w.Push || !owedEmail)
			email = n.email && !owedEmail && (w.Email || !owedPush)
			return push, email
		}
		for _, n := range services {
			push, email := mark(n.channels, wantService)
			if n.tireIDs != nil {
				s.setTiresNotified(ctx, n.tireIDs, &n.tireState, push, email)
				continue
			}
			s.markNotified(ctx, n.item, push, email)
		}
		for _, n := range documents {
			push, email := mark(n.channels, wantDocument)
			s.markDocumentNotified(ctx, n.id, n.status, push, email)
		}
		for _, n := range covered {
			push, email := mark(n.channels, wantWarranty)
			s.markWarrantyNotified(ctx, n.id, n.state, push, email)
		}
		for _, n := range dropped {
			push, email := mark(n.channels, wantEconomy)
			s.markEconomyNotified(ctx, n.vehicleID, channels{push: n.push && !push, email: n.email && !email})
		}
		if emailed || pushed > 0 {
			s.log.Info("reminders sent", "user_id", userID, "email", emailed, "push", pushed)
		}
	}
}

// channels says which of push and email still have to hear about an item.
type channels struct{ push, email bool }

// pushNotice is the short form of a reminder digest. It names vehicles and
// items only; it can show on a locked screen.
func pushNotice(services []reminderDTO, serviceLines, docLines, warrantyLines []string, drops []economyNotice) push.Message {
	items := make([]string, 0, len(services)+len(docLines)+len(warrantyLines)+len(drops))
	for _, d := range services {
		status := map[string]string{
			reminders.StatusUpcoming: "coming up",
			reminders.StatusDue:      "due now",
			reminders.StatusOverdue:  "past due",
		}[d.Status]
		if d.StatusEstimated {
			status += " (estimated)"
		}
		items = append(items, fmt.Sprintf("%s: %s %s", d.VehicleName, oneLine(d.Title), status))
	}
	for _, l := range docLines {
		items = append(items, strings.TrimPrefix(l, "- "))
	}
	for _, l := range warrantyLines {
		items = append(items, strings.TrimPrefix(l, "- "))
	}
	for _, d := range drops {
		items = append(items, d.summary())
	}
	title := fmt.Sprintf("%d items need attention", len(items))
	if len(items) == 1 {
		title = "1 item needs attention"
	}
	if len(items) > 4 {
		items = append(items[:4], fmt.Sprintf("and %d more", len(items)-4))
	}
	path := "service"
	switch {
	case len(serviceLines) > 0:
	case len(docLines) > 0:
		path = "vehicles"
	case len(warrantyLines) > 0:
		path = "service?tab=warranties"
	case len(drops) == 1:
		path = fmt.Sprintf("vehicles/%d?tab=fuel", drops[0].vehicleID)
	default:
		path = "vehicles"
	}
	return push.Message{Title: title, Body: strings.Join(items, "\n"), Path: path, Tag: "reminders"}
}

func (s *Server) sendReminderEmail(ctx context.Context, u store.User, notify []reminderDTO, lines, docLines, warrantyLines []string, drops []economyNotice) error {
	docs, covers := len(docLines), len(warrantyLines)
	estimated := ""
	for _, d := range notify {
		if d.StatusEstimated {
			estimated = "Items marked ESTIMATED are projected from your recent driving, not from a recorded odometer reading. " +
				"Log a fill-up or service with the odometer to confirm.\n\n"
			break
		}
	}
	var body strings.Builder
	if len(lines) > 0 {
		body.WriteString("These scheduled services need attention:\n\n" + strings.Join(lines, "\n") + "\n\n" + estimated)
	}
	if len(docLines) > 0 {
		body.WriteString("These vehicle documents are expiring or have expired:\n\n" + strings.Join(docLines, "\n") + "\n\n")
	}
	if covers > 0 {
		body.WriteString("These warranties are ending or have ended:\n\n" + strings.Join(warrantyLines, "\n") + "\n\n")
		if len(lines) == 0 && strings.Contains(strings.Join(warrantyLines, ""), "ESTIMATED") {
			body.WriteString("Items marked ESTIMATED are projected from your recent driving.\n\n")
		}
	}
	if len(drops) > 0 {
		body.WriteString("Fuel economy has dropped:\n\n")
		for _, d := range drops {
			fmt.Fprintf(&body, "- %s (%d%% %s)\n  Fill-ups: %svehicles/%d?tab=fuel\n", d.summary(), d.drop.Percent,
				worseWord(d.drop.EconomyUnit), strings.TrimSuffix(s.cfg.BaseURL.String(), "/")+"/", d.vehicleID)
		}
		body.WriteString("\nTire pressure, a dragging brake or a dirty air filter are common causes. Cold weather, towing " +
			"and short trips lower economy too. A mistyped odometer or volume looks the same, so check the fill-ups first.\n\n")
	}
	if len(lines)+docs+covers > 0 {
		body.WriteString("Open " + brand.Name + " to log the service, renew the document or adjust the schedule: " + s.cfg.BaseURL.String() + "/\n")
	}
	body.WriteString("\nYou can change reminder thresholds or turn off these emails in Settings.\n")
	var subject string
	switch {
	case len(notify)+docs+covers == 0:
		subject = brand.Name + ": fuel economy has dropped"
	case len(drops) > 0:
		subject = fmt.Sprintf(brand.Name+": %d item(s) need attention", len(notify)+docs+covers+len(drops))
	case docs+covers == 0:
		subject = fmt.Sprintf(brand.Name+": %d scheduled service(s) need attention", len(notify))
	case len(notify)+covers == 0:
		subject = fmt.Sprintf(brand.Name+": %d vehicle document(s) expiring", docs)
	case len(notify)+docs == 0:
		subject = fmt.Sprintf(brand.Name+": %d warranty notice(s)", covers)
	default:
		subject = fmt.Sprintf(brand.Name+": %d item(s) need attention", len(notify)+docs+covers)
	}
	return s.sendMail(ctx, *u.Email, subject, body.String())
}

// serviceNotice is one scheduled service that at least one channel owes.
type serviceNotice struct {
	channels
	item reminderDTO
	line string
	// For an entry worked out from tires: which ones, and what to remember.
	tireIDs   []int64
	tireState string
}

// serviceNotices picks the scheduled services whose state warrants a notice
// and clears the notified state of those that are back to OK.
func (s *Server) serviceNotices(ctx context.Context, u store.User, rems []store.Reminder) ([]serviceNotice, error) {
	if len(rems) == 0 {
		return nil, nil
	}
	evaluated, err := s.evaluateReminders(ctx, u, rems, nil)
	if err != nil {
		return nil, err
	}
	byID := map[int64]store.Reminder{}
	for _, r := range rems {
		byID[r.ID] = r
	}
	var out []serviceNotice
	for _, d := range evaluated {
		rem := byID[d.ID]
		if d.Status == reminders.StatusOK {
			if rem.LastNotifiedState != nil {
				_ = s.db.W.SetReminderNotified(ctx, store.SetReminderNotifiedParams{LastNotifiedState: nil, LastNotifiedAt: nil, ID: rem.ID})
			}
			if rem.EmailNotifiedState != nil {
				_ = s.db.W.SetReminderEmailNotified(ctx, store.SetReminderEmailNotifiedParams{EmailNotifiedState: nil, EmailNotifiedAt: nil, ID: rem.ID})
			}
			continue
		}
		c := channels{
			push:  s.shouldNotify(d.Status, rem.LastNotifiedState, rem.LastNotifiedAt),
			email: s.shouldNotify(d.Status, rem.EmailNotifiedState, rem.EmailNotifiedAt),
		}
		if c.push || c.email {
			out = append(out, serviceNotice{channels: c, item: d, line: describeReminder(d, u)})
		}
	}
	return out, nil
}

// shouldNotify reports whether an item in status st needs a notice, given
// what was last sent: on a first non-OK state, on any worsening, and weekly
// while overdue.
func (s *Server) shouldNotify(st string, lastState *string, lastAt *int64) bool {
	last := ""
	if lastState != nil {
		last = *lastState
	}
	repeat := st == reminders.StatusOverdue && last == reminders.StatusOverdue &&
		lastAt != nil && s.now().Sub(time.Unix(*lastAt, 0)) > overdueRepeat
	return last == "" || reminders.Worse(st, last) || repeat
}

// documentNotice is one document that at least one channel owes.
type documentNotice struct {
	channels
	id     int64
	status string
	line   string
}

// documentNotices picks the owner's documents whose expiry state warrants a
// notice. Documents of archived vehicles are skipped (a sold car's
// registration isn't news). Lines name the type, label, vehicle and date
// only: document numbers stay out of email.
func (s *Server) documentNotices(ctx context.Context, u store.User, docs []store.Document) ([]documentNotice, error) {
	if len(docs) == 0 {
		return nil, nil
	}
	today := reminders.Today(s.now(), u.Timezone)
	vehicles := map[int64]store.Vehicle{}
	var out []documentNotice
	for _, d := range docs {
		v, ok := vehicles[d.VehicleID]
		if !ok {
			var err error
			v, err = s.db.R.GetVehicle(ctx, store.GetVehicleParams{ID: d.VehicleID, UserID: u.ID})
			if err != nil {
				return nil, err
			}
			vehicles[d.VehicleID] = v
		}
		if v.ArchivedAt != nil {
			continue
		}
		res := documentStatus(d, u.ReminderLeadDays, today)
		if res.Status == reminders.StatusOK {
			if d.LastNotifiedState != nil {
				_ = s.db.W.SetDocumentNotified(ctx, store.SetDocumentNotifiedParams{LastNotifiedState: nil, LastNotifiedAt: nil, ID: d.ID})
			}
			if d.EmailNotifiedState != nil {
				_ = s.db.W.SetDocumentEmailNotified(ctx, store.SetDocumentEmailNotifiedParams{EmailNotifiedState: nil, EmailNotifiedAt: nil, ID: d.ID})
			}
			continue
		}
		c := channels{
			push:  s.shouldNotify(res.Status, d.LastNotifiedState, d.LastNotifiedAt),
			email: s.shouldNotify(res.Status, d.EmailNotifiedState, d.EmailNotifiedAt),
		}
		if c.push || c.email {
			out = append(out, documentNotice{channels: c, id: d.ID, status: res.Status, line: describeDocument(d, v, res)})
		}
	}
	return out, nil
}

func (s *Server) markDocumentNotified(ctx context.Context, id int64, status string, push, email bool) {
	now := s.unix()
	if push {
		_ = s.db.W.SetDocumentNotified(ctx, store.SetDocumentNotifiedParams{LastNotifiedState: &status, LastNotifiedAt: &now, ID: id})
	}
	if email {
		_ = s.db.W.SetDocumentEmailNotified(ctx, store.SetDocumentEmailNotifiedParams{EmailNotifiedState: &status, EmailNotifiedAt: &now, ID: id})
	}
}

var documentTypeLabels = map[string]string{
	"registration": "Registration", "insurance": "Insurance card", "inspection": "Inspection",
	"emissions": "Emissions test", "title": "Title", "warranty": "Warranty", "other": "Document",
}

func describeDocument(d store.Document, v store.Vehicle, res reminders.Result) string {
	name := documentTypeLabels[d.DocType]
	if d.Label != nil {
		name += " (" + oneLine(*d.Label) + ")"
	}
	var when string
	days := 0
	if res.DaysRemaining != nil {
		days = *res.DaysRemaining
	}
	switch res.Status {
	case reminders.StatusUpcoming:
		when = fmt.Sprintf("EXPIRES in %d day(s), on %s", days, *d.ExpiresOn)
	case reminders.StatusDue:
		when = "EXPIRES TODAY"
	default:
		when = fmt.Sprintf("EXPIRED %d day(s) ago, on %s", -days, *d.ExpiresOn)
	}
	return fmt.Sprintf("- %s: %s %s", vehicleName(v), name, when)
}

// worseWord says which way the figures move when economy drops in a unit.
func worseWord(unit string) string {
	if unit == units.LPer100Km {
		return "more fuel than usual"
	}
	return "below usual"
}

// oneLine strips line breaks from user text placed in a plain-text email.
func oneLine(s string) string {
	return strings.Join(strings.Fields(s), " ")
}

func (s *Server) markNotified(ctx context.Context, d reminderDTO, push, email bool) {
	now, st := s.unix(), d.Status
	if push {
		_ = s.db.W.SetReminderNotified(ctx, store.SetReminderNotifiedParams{LastNotifiedState: &st, LastNotifiedAt: &now, ID: d.ID})
	}
	if email {
		_ = s.db.W.SetReminderEmailNotified(ctx, store.SetReminderEmailNotifiedParams{EmailNotifiedState: &st, EmailNotifiedAt: &now, ID: d.ID})
	}
}

func describeReminder(d reminderDTO, u store.User) string {
	label := map[string]string{
		reminders.StatusUpcoming: "APPROACHING",
		reminders.StatusDue:      "DUE NOW",
		reminders.StatusOverdue:  "PAST DUE",
	}[d.Status]
	if d.StatusEstimated {
		label += ", ESTIMATED"
	}
	var parts []string
	if d.DistanceRemaining != nil {
		if *d.DistanceRemaining >= 0 {
			parts = append(parts, fmt.Sprintf("in %d %s", *d.DistanceRemaining, d.OdometerUnit))
		} else {
			parts = append(parts, fmt.Sprintf("%d %s over", -*d.DistanceRemaining, d.OdometerUnit))
		}
	}
	if d.DaysRemaining != nil {
		if *d.DaysRemaining >= 0 {
			parts = append(parts, fmt.Sprintf("in %d days", *d.DaysRemaining))
		} else {
			parts = append(parts, fmt.Sprintf("%d days late", -*d.DaysRemaining))
		}
	}
	if e := d.Estimate; e != nil {
		parts = append(parts, describeEstimate(*e, d.OdometerUnit))
	}
	return fmt.Sprintf("- [%s] %s: %s (%s)", label, d.VehicleName, d.Title, strings.Join(parts, ", "))
}

// describeEstimate words a mileage projection for email. It always says it
// is an estimate and how confident it is.
func describeEstimate(e estimateDTO, unit string) string {
	when := e.DueDate
	if t, err := time.Parse(time.DateOnly, e.DueDate); err == nil {
		when = t.Format("Jan 2, 2006")
	}
	var s string
	if e.DistanceRemaining >= 0 {
		s = fmt.Sprintf("estimated due around %s, about %d %s to go", when, e.DistanceRemaining, unit)
	} else {
		s = fmt.Sprintf("estimated to have come due around %s, about %d %s ago", when, -e.DistanceRemaining, unit)
	}
	return fmt.Sprintf("%s (%s confidence, from your driving since %s)", s, e.Confidence, firstReadingNote(e))
}

// firstReadingNote names the start of the readings window for context.
func firstReadingNote(e estimateDTO) string {
	t, err := time.Parse(time.DateOnly, e.LastReadingDate)
	if err != nil {
		return "your recent records"
	}
	return t.AddDate(0, 0, -e.SpanDays).Format("Jan 2, 2006")
}
