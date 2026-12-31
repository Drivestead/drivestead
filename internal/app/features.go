package app

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"slices"

	"github.com/Drivestead/drivestead/internal/db/store"
	"github.com/Drivestead/drivestead/internal/httpx"
)

// Parts of the app an admin can leave out of the menus, for everyone. This is
// about a simpler screen, not access: the server keeps answering for a hidden
// feature, and its records, reminders, reports and exports carry on. The one
// exception is Tires, whose line in the schedule and its alerts go too: they
// are only a view of the tires (see tires_schedule.go).

const settingHiddenFeatures = "hidden_features" // JSON list of names

// hideableFeatures are the names the interface knows, in the order it shows
// them. Keep in step with web/src/lib/features.ts.
var hideableFeatures = []string{"insights", "reports", "upgrades", "expenses", "warranties", "documents", "photos", featureTires, featureIssues, featureTimeline}

// hiddenFeatures reads the list. Names this version doesn't know are left out.
func hiddenFeatures(ctx context.Context, q *store.Queries) ([]string, error) {
	hidden := []string{}
	raw, err := q.GetSystemSetting(ctx, settingHiddenFeatures)
	if errors.Is(err, sql.ErrNoRows) {
		return hidden, nil
	}
	if err != nil {
		return hidden, err
	}
	var saved []string
	if err := json.Unmarshal([]byte(raw), &saved); err != nil {
		return hidden, err
	}
	for _, name := range hideableFeatures {
		if slices.Contains(saved, name) {
			hidden = append(hidden, name)
		}
	}
	return hidden, nil
}

// handlePutFeature shows or hides one feature, so that two admins changing
// different ones don't undo each other.
func (s *Server) handlePutFeature(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Name  string `json:"name"`
		Shown *bool  `json:"shown"`
	}
	if err := httpx.Decode(w, r, &in); err != nil {
		badRequest(w, err.Error())
		return
	}
	if !slices.Contains(hideableFeatures, in.Name) || in.Shown == nil {
		badRequest(w, "choose one of the listed features")
		return
	}
	ctx, actor := r.Context(), uid(r)
	var hidden []string
	changed := false
	err := s.db.Tx(ctx, func(q *store.Queries) error {
		var err error
		if hidden, err = hiddenFeatures(ctx, q); err != nil {
			// A list that can't be read counts as empty everywhere, so start over.
			s.log.Error("load hidden features", "err", err)
		}
		if changed = slices.Contains(hidden, in.Name) == *in.Shown; !changed {
			return nil
		}
		if *in.Shown {
			hidden = slices.DeleteFunc(hidden, func(n string) bool { return n == in.Name })
		} else {
			hidden = append(hidden, in.Name)
		}
		raw, err := json.Marshal(hidden)
		if err != nil {
			return err
		}
		return q.SetSystemSetting(ctx, store.SetSystemSettingParams{
			Key: settingHiddenFeatures, Value: string(raw), UpdatedAt: s.unix(), UpdatedBy: &actor})
	})
	if err != nil {
		s.dbErr(w, r, err)
		return
	}
	if changed {
		s.audit(r, &actor, "", "feature_"+map[bool]string{true: "shown", false: "hidden"}[*in.Shown], in.Name)
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"hidden_features": hidden})
}
