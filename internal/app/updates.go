package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strconv"
	"time"

	"github.com/Drivestead/drivestead/internal/db/store"
	"github.com/Drivestead/drivestead/internal/httpx"
)

// New version notice.
//
// Off until an admin turns the check on. Then the server, never the browser,
// asks GitHub about once a day for the latest release. The request carries no
// identifier, version or address of this install. The answer is untrusted:
// only a plain version number is taken from it, and the link to the release
// notes is built here. Nothing is ever downloaded or installed.

const (
	settingUpdates      = "update_check"       // JSON updateSettings
	settingUpdateResult = "update_check_state" // JSON updateResult

	latestReleaseURL = "https://api.github.com/repos/Drivestead/drivestead/releases/latest"
	releasePage      = "https://github.com/Drivestead/drivestead/releases/tag/v"

	updateEvery   = 24 * time.Hour
	updateTimeout = 10 * time.Second
	updateMaxBody = 1 << 20
)

type updateSettings struct {
	Check     bool   `json:"check"`
	Banner    bool   `json:"banner"`
	Dismissed string `json:"dismissed"` // version whose banner was closed
	EverOn    bool   `json:"ever_on"`
}

type updateResult struct {
	CheckedAt int64  `json:"checked_at"`
	Latest    string `json:"latest"` // last good answer; kept when a check fails
	Error     string `json:"error"`
}

var (
	versionPattern = regexp.MustCompile(`^v?(\d{1,6})\.(\d{1,6})\.(\d{1,6})$`)
	errNoVersion   = errors.New("the answer didn't name a version")
)

func parseVersion(s string) (v [3]int, ok bool) {
	m := versionPattern.FindStringSubmatch(s)
	if m == nil {
		return v, false
	}
	for i := range v {
		v[i], _ = strconv.Atoi(m[i+1])
	}
	return v, true
}

func newerVersion(latest, current string) bool {
	l, ok1 := parseVersion(latest)
	c, ok2 := parseVersion(current)
	if !ok1 || !ok2 {
		return false // a build that isn't a release is never called out of date
	}
	for i := range l {
		if l[i] != c[i] {
			return l[i] > c[i]
		}
	}
	return false
}

// updateClient refuses redirects to anywhere but the same host over HTTPS.
func updateClient(transport http.RoundTripper) *http.Client {
	return &http.Client{
		Timeout:   updateTimeout,
		Transport: transport,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) > 3 || req.URL.Scheme != "https" || req.URL.Host != via[0].URL.Host {
				return errors.New("redirected elsewhere")
			}
			return nil
		},
	}
}

// fetchLatest returns the latest release as "x.y.z".
func (s *Server) fetchLatest(ctx context.Context) (string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, latestReleaseURL, nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("User-Agent", "update-check")
	req.Header.Set("Accept", "application/vnd.github+json")
	res, err := updateClient(s.updateTransport).Do(req)
	if err != nil {
		return "", errors.New("couldn't reach GitHub")
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return "", fmt.Errorf("GitHub answered with status %d", res.StatusCode)
	}
	var out struct {
		Tag string `json:"tag_name"`
	}
	if err := json.NewDecoder(io.LimitReader(res.Body, updateMaxBody)).Decode(&out); err != nil {
		return "", errNoVersion
	}
	v, ok := parseVersion(out.Tag)
	if !ok {
		return "", errNoVersion
	}
	return fmt.Sprintf("%d.%d.%d", v[0], v[1], v[2]), nil
}

func (s *Server) saveJSONSetting(ctx context.Context, key string, v any, actor *int64) error {
	raw, err := json.Marshal(v)
	if err != nil {
		return err
	}
	return s.db.W.SetSystemSetting(ctx, store.SetSystemSettingParams{Key: key, Value: string(raw), UpdatedAt: s.unix(), UpdatedBy: actor})
}

// runUpdateCheck asks for the latest release if the check is on and due, or
// if force is set and the check is on. Failures are recorded, not logged
// loudly: a server without internet access is a normal setup.
func (s *Server) runUpdateCheck(ctx context.Context, force bool) {
	s.updateMu.Lock()
	defer s.updateMu.Unlock()
	var set updateSettings
	var res updateResult
	if err := s.loadJSONSetting(ctx, settingUpdates, &set); err != nil || !set.Check {
		return
	}
	if err := s.loadJSONSetting(ctx, settingUpdateResult, &res); err != nil {
		res = updateResult{}
	}
	// An hour of slack, so an hourly caller still checks once a day.
	if !force && s.now().Sub(time.Unix(res.CheckedAt, 0)) < updateEvery-time.Hour {
		return
	}
	latest, err := s.fetchLatest(ctx)
	res.CheckedAt, res.Error = s.unix(), ""
	if err != nil {
		res.Error = err.Error()
		s.log.Debug("update check", "err", err)
	} else {
		res.Latest = latest
	}
	if err := s.saveJSONSetting(ctx, settingUpdateResult, res, nil); err != nil {
		s.log.Error("update check: save", "err", err)
	}
}

type updatesDTO struct {
	Check     bool   `json:"check"`
	Banner    bool   `json:"banner"`
	Current   string `json:"current"`
	Release   bool   `json:"release_build"` // false: this build can't be compared
	Latest    string `json:"latest"`
	Available bool   `json:"available"`
	URL       string `json:"url"` // release notes of Latest
	Dismissed bool   `json:"dismissed"`
	CheckedAt int64  `json:"checked_at"`
	Error     string `json:"error"`
}

func (s *Server) updates(ctx context.Context) (updatesDTO, error) {
	var set updateSettings
	var res updateResult
	if err := s.loadJSONSetting(ctx, settingUpdates, &set); err != nil {
		return updatesDTO{}, err
	}
	if err := s.loadJSONSetting(ctx, settingUpdateResult, &res); err != nil {
		return updatesDTO{}, err
	}
	_, release := parseVersion(Version)
	out := updatesDTO{Check: set.Check, Banner: set.Banner, Current: Version, Release: release}
	if !set.Check {
		return out, nil // nothing from an earlier check is shown while it is off
	}
	out.CheckedAt, out.Error = res.CheckedAt, res.Error
	// Checked again on the way out, since the link is built from it.
	if _, ok := parseVersion(res.Latest); ok {
		out.Latest, out.URL = res.Latest, releasePage+res.Latest
		out.Available = newerVersion(res.Latest, Version)
		out.Dismissed = set.Dismissed == res.Latest
	}
	return out, nil
}

func (s *Server) writeUpdates(w http.ResponseWriter, r *http.Request) {
	out, err := s.updates(r.Context())
	if err != nil {
		s.dbErr(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusOK, out)
}

func (s *Server) handleGetUpdates(w http.ResponseWriter, r *http.Request) { s.writeUpdates(w, r) }

// changeUpdateSettings applies change to the stored settings.
func (s *Server) changeUpdateSettings(ctx context.Context, actor int64, change func(*updateSettings)) (before, after updateSettings, err error) {
	s.updateMu.Lock()
	defer s.updateMu.Unlock()
	if err = s.loadJSONSetting(ctx, settingUpdates, &before); err != nil {
		return
	}
	after = before
	change(&after)
	err = s.saveJSONSetting(ctx, settingUpdates, after, &actor)
	return
}

func (s *Server) handlePutUpdates(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Check  *bool `json:"check"`
		Banner *bool `json:"banner"`
	}
	if err := httpx.Decode(w, r, &in); err != nil {
		badRequest(w, err.Error())
		return
	}
	actor := uid(r)
	before, after, err := s.changeUpdateSettings(r.Context(), actor, func(u *updateSettings) {
		if in.Check != nil {
			u.Check = *in.Check
			// Turning the check on brings the banner with it, unless said otherwise.
			if *in.Check && in.Banner == nil && !u.EverOn {
				u.Banner = true
			}
			u.EverOn = u.EverOn || *in.Check
		}
		if in.Banner != nil {
			u.Banner = *in.Banner
		}
	})
	if err != nil {
		s.dbErr(w, r, err)
		return
	}
	onOff := func(b bool) string { return map[bool]string{true: "on", false: "off"}[b] }
	if before.Check != after.Check {
		s.audit(r, &actor, "", "update_check_"+onOff(after.Check), "")
	}
	if before.Banner != after.Banner {
		s.audit(r, &actor, "", "update_banner_"+onOff(after.Banner), "")
	}
	if after.Check && !before.Check {
		s.runUpdateCheck(r.Context(), true)
	}
	s.writeUpdates(w, r)
}

func (s *Server) handleDismissUpdate(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Version string `json:"version"`
	}
	if err := httpx.Decode(w, r, &in); err != nil {
		badRequest(w, err.Error())
		return
	}
	if _, ok := parseVersion(in.Version); !ok {
		badRequest(w, "not a version number")
		return
	}
	if _, _, err := s.changeUpdateSettings(r.Context(), uid(r), func(u *updateSettings) { u.Dismissed = in.Version }); err != nil {
		s.dbErr(w, r, err)
		return
	}
	s.writeUpdates(w, r)
}
