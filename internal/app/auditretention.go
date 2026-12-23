package app

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strconv"

	"github.com/Drivestead/drivestead/internal/db/store"
	"github.com/Drivestead/drivestead/internal/httpx"
)

// How long the audit log is kept, and how large it may grow. Both are set by
// an admin on the Audit Log page.

const (
	settingAuditRetention = "audit_retention_days"
	settingAuditMax       = "audit_max_entries"

	defaultAuditRetention = 365
	// auditProtectedDays is how long admin and security events are kept
	// whatever the size limit says, so that flooding the log can't push out
	// the evidence.
	auditProtectedDays = 90
)

var (
	auditRetentionChoices = []int64{90, 180, 365, 730, 1825}
	auditMaxChoices       = []int64{0, 10_000, 50_000, 100_000, 500_000} // 0 = no limit
)

type auditLimits struct {
	RetentionDays int64 `json:"retention_days"`
	MaxEntries    int64 `json:"max_entries"`
}

func (s *Server) auditLimits(ctx context.Context) (auditLimits, error) {
	l := auditLimits{RetentionDays: defaultAuditRetention}
	for key, dst := range map[string]*int64{settingAuditRetention: &l.RetentionDays, settingAuditMax: &l.MaxEntries} {
		v, err := s.db.R.GetSystemSetting(ctx, key)
		if errors.Is(err, sql.ErrNoRows) {
			continue
		}
		if err != nil {
			return l, err
		}
		if *dst, err = strconv.ParseInt(v, 10, 64); err != nil {
			return l, fmt.Errorf("setting %s: %w", key, err)
		}
	}
	// Never act on a value the page couldn't have saved.
	if !slices.Contains(auditRetentionChoices, l.RetentionDays) || !slices.Contains(auditMaxChoices, l.MaxEntries) {
		return l, errors.New("invalid audit log settings")
	}
	return l, nil
}

// trimAuditLog applies the limits and returns how many entries it removed.
func (s *Server) trimAuditLog(ctx context.Context, q *store.Queries, l auditLimits) (int64, error) {
	now := s.now()
	removed, err := q.PruneAuthEvents(ctx, now.AddDate(0, 0, -int(l.RetentionDays)).Unix())
	if err != nil || l.MaxEntries == 0 {
		return removed, err
	}
	total, err := q.CountAuthEvents(ctx)
	if err != nil || total <= l.MaxEntries {
		return removed, err
	}
	n, err := q.TrimAuthEvents(ctx, store.TrimAuthEventsParams{
		ProtectedSince: now.AddDate(0, 0, -auditProtectedDays).Unix(), Excess: total - l.MaxEntries})
	return removed + n, err
}

// pruneAuditLog is the hourly job. If the settings can't be read it removes
// nothing, rather than fall back to limits the admin didn't choose.
func (s *Server) pruneAuditLog(ctx context.Context) {
	l, err := s.auditLimits(ctx)
	if err == nil {
		err = s.db.Tx(ctx, func(q *store.Queries) error {
			_, err := s.trimAuditLog(ctx, q, l)
			return err
		})
	}
	if err != nil {
		s.log.Error("audit log cleanup", "err", err)
	}
}

func (s *Server) handleGetAuditSettings(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	l, err := s.auditLimits(ctx)
	if err != nil {
		s.dbErr(w, r, err)
		return
	}
	entries, err := s.db.R.CountAuthEvents(ctx)
	if err != nil {
		s.dbErr(w, r, err)
		return
	}
	recent, err := s.db.R.CountRecentSecurityEvents(ctx, s.now().AddDate(0, 0, -auditProtectedDays).Unix())
	if err != nil {
		s.dbErr(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusOK, map[string]any{
		"retention_days": l.RetentionDays, "max_entries": l.MaxEntries,
		"retention_choices": auditRetentionChoices, "max_choices": auditMaxChoices,
		"entries": entries, "protected_days": auditProtectedDays,
		// The limit can't be met while this many entries are protected.
		"limit_blocked": l.MaxEntries > 0 && recent > l.MaxEntries,
	})
}

var errDryRun = errors.New("dry run")

// handlePutAuditSettings saves the limits and applies them at once. With
// dry_run it only reports how many entries that would remove.
func (s *Server) handlePutAuditSettings(w http.ResponseWriter, r *http.Request) {
	var in struct {
		auditLimits
		DryRun bool `json:"dry_run"`
	}
	if err := httpx.Decode(w, r, &in); err != nil {
		badRequest(w, err.Error())
		return
	}
	if !slices.Contains(auditRetentionChoices, in.RetentionDays) || !slices.Contains(auditMaxChoices, in.MaxEntries) {
		badRequest(w, "choose one of the listed values")
		return
	}
	// Step-up: shortening the log destroys evidence.
	if !s.requireStepUp(w, r) {
		return
	}
	ctx := r.Context()
	old, err := s.auditLimits(ctx)
	if err != nil {
		// A broken stored value is replaced, not a reason to be stuck.
		s.log.Warn("audit log settings", "err", err)
	}
	p := principal(r)
	var removed int64
	err = s.db.Tx(ctx, func(q *store.Queries) error {
		for key, v := range map[string]int64{settingAuditRetention: in.RetentionDays, settingAuditMax: in.MaxEntries} {
			if err := q.SetSystemSetting(ctx, store.SetSystemSettingParams{
				Key: key, Value: strconv.FormatInt(v, 10), UpdatedAt: s.unix(), UpdatedBy: &p.User.ID}); err != nil {
				return err
			}
		}
		var err error
		if removed, err = s.trimAuditLog(ctx, q, in.auditLimits); err == nil && in.DryRun {
			err = errDryRun
		}
		return err
	})
	if err != nil && !errors.Is(err, errDryRun) {
		s.dbErr(w, r, err)
		return
	}
	if !in.DryRun {
		limit := func(n int64) string {
			if n == 0 {
				return "none"
			}
			return strconv.FormatInt(n, 10)
		}
		s.audit(r, &p.User.ID, p.User.Username, "audit_settings_changed",
			fmt.Sprintf("keep %d -> %d days, max entries %s -> %s, %d removed",
				old.RetentionDays, in.RetentionDays, limit(old.MaxEntries), limit(in.MaxEntries), removed))
	}
	httpx.JSON(w, http.StatusOK, map[string]int64{"removed": removed})
}
