package server

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/chxcode/clusternet-dashboard/internal/kube"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/util/validation"
)

type preferenceOptions struct {
	store    kube.PreferenceStore
	hosts    map[string]bool
	basePath string
}

func WithPreferenceSync(enabled bool, store kube.PreferenceStore, hosts ...string) Option {
	return func(o *options) {
		if enabled {
			o.preferences = &preferenceOptions{store: store, hosts: writeHostSet(hosts)}
		}
	}
}

func (o options) preferenceScope(r *http.Request) string {
	user := account(r)
	if user == "" || o.preferences == nil || o.explorer == nil {
		return ""
	}
	return o.preferences.store.Scope(o.connection, o.preferences.basePath, user)
}

func (o options) preferenceBrowserScope(r *http.Request) string {
	scope := o.preferenceScope(r)
	if scope == "" {
		return ""
	}
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
	defer cancel()
	browser, err := o.explorer.PreferenceBrowserScope(ctx, o.preferences.store, scope)
	if err != nil {
		return ""
	}
	return browser
}

// Keep a closed schema: a browser cannot upload its entire localStorage,
// terminal history or arbitrary resource objects with a preferences update.
type preferenceSnapshot struct {
	Version string         `json:"version"`
	Data    preferenceData `json:"data"`
}
type preferenceData struct {
	Profiles map[string]siteProfile `json:"profiles"`
	Views    []savedView            `json:"views"`
	Groups   []savedGroup           `json:"groups"`
	Rules    []savedCoverageRule    `json:"rules"`
}
type siteProfile struct {
	Alias    string `json:"alias"`
	Note     string `json:"note"`
	Favorite bool   `json:"favorite"`
}
type savedView struct {
	Name   string `json:"name"`
	Filter struct {
		Status     string `json:"status"`
		App        string `json:"app"`
		LabelQuery string `json:"labelQuery"`
		Favorites  *bool  `json:"favorites,omitempty"`
	} `json:"filter"`
}
type savedGroup struct {
	ID     string   `json:"id"`
	Name   string   `json:"name"`
	Mode   string   `json:"mode"`
	IDs    []string `json:"ids"`
	Labels string   `json:"labels"`
}
type savedCoverageRule struct {
	Name          string   `json:"name"`
	Scope         string   `json:"scope"`
	IDs           []string `json:"ids"`
	Labels        string   `json:"labels"`
	Subscriptions []string `json:"subscriptions"`
}

func validPreferenceScope(mode string, ids []string, labels string) bool {
	if ids == nil {
		return false
	}
	switch mode {
	case "ids":
		if len(ids) == 0 || labels != "" {
			return false
		}
		seen := map[string]bool{}
		for _, id := range ids {
			if strings.TrimSpace(id) == "" || seen[id] {
				return false
			}
			seen[id] = true
		}
	case "labels":
		if len(ids) > 0 {
			return false
		}
		seen := map[string]bool{}
		for part := range strings.SplitSeq(strings.ReplaceAll(labels, "，", ","), ",") {
			key, value, ok := strings.Cut(strings.TrimSpace(part), "=")
			if !ok || len(validation.IsQualifiedName(key)) != 0 || len(validation.IsValidLabelValue(value)) != 0 || seen[key] {
				return false
			}
			seen[key] = true
		}
	case "all":
		return len(ids) == 0 && labels == ""
	default:
		return false
	}
	return true
}

func (d preferenceData) valid() bool {
	if d.Profiles == nil || d.Views == nil || d.Groups == nil || d.Rules == nil {
		return false
	}
	for key, p := range d.Profiles {
		uid, ok := strings.CutPrefix(key, "uid:")
		if !ok || strings.TrimSpace(uid) == "" || utf8.RuneCountInString(p.Alias) > 60 || utf8.RuneCountInString(p.Note) > 500 {
			return false
		}
	}
	names := map[string]bool{}
	for _, v := range d.Views {
		if strings.TrimSpace(v.Name) == "" || utf8.RuneCountInString(v.Name) > 40 || names[v.Name] {
			return false
		}
		names[v.Name] = true
		switch v.Filter.Status {
		case "all", "online", "offline", "unknown", "attention":
		default:
			return false
		}
	}
	groups := map[string]bool{}
	groupNames := map[string]bool{}
	for _, g := range d.Groups {
		if strings.TrimSpace(g.Name) == "" || utf8.RuneCountInString(g.Name) > 40 || groupNames[g.Name] || strings.TrimSpace(g.ID) == "" || groups[g.ID] {
			return false
		}
		if g.Mode == "all" || !validPreferenceScope(g.Mode, g.IDs, g.Labels) {
			return false
		}
		groups[g.ID] = true
		groupNames[g.Name] = true
	}
	rules := map[string]bool{}
	for _, r := range d.Rules {
		if strings.TrimSpace(r.Name) == "" || rules[r.Name] || utf8.RuneCountInString(r.Name) > 60 || len(r.Subscriptions) == 0 || !validPreferenceScope(r.Scope, r.IDs, r.Labels) {
			return false
		}
		rules[r.Name] = true
		for _, s := range r.Subscriptions {
			ns, name, ok := strings.Cut(s, "/")
			if !ok || len(validation.IsDNS1123Label(ns)) != 0 || len(validation.IsDNS1123Subdomain(name)) != 0 {
				return false
			}
		}
	}
	return true
}

func decodePreferences(raw []byte, target any) bool {
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	return utf8.Valid(raw) && decoder.Decode(target) == nil && errors.Is(decoder.Decode(&struct{}{}), io.EOF)
}

func (o options) syncPreferences(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	scope := o.preferenceScope(r)
	if scope == "" {
		http.Error(w, "preference sync unavailable", http.StatusForbidden)
		return
	}
	var request preferenceSnapshot
	var replacement string
	if r.Method == http.MethodPut {
		if !o.allowWorkspaceJSON(w, r, true, o.preferences.hosts) {
			return
		}
		raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 512<<10))
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			http.Error(w, "preference payload too large", http.StatusRequestEntityTooLarge)
			return
		}
		if err != nil || !decodePreferences(raw, &request) || request.Version == "" || !request.Data.valid() {
			http.Error(w, "invalid preference data", http.StatusBadRequest)
			return
		}
		encoded, _ := json.Marshal(request.Data)
		replacement = string(encoded)
	} else if !o.allowWorkspaceOrigin(w, r, true, o.preferences.hosts) {
		return
	}

	version, stored, err := o.explorer.Preferences(r.Context(), o.preferences.store, scope, kube.PreferenceRequest{
		ExpectedScope: r.Header.Get("X-Preference-Scope"), Version: request.Version, Replacement: replacement,
	})
	if err != nil {
		// Upstream errors can include a rejected patch or another user's data.
		switch {
		case apierrors.IsConflict(err):
			http.Error(w, "preferences changed", http.StatusConflict)
		case apierrors.IsForbidden(err), apierrors.IsUnauthorized(err):
			http.Error(w, "preference storage forbidden", http.StatusForbidden)
		case apierrors.IsRequestEntityTooLargeError(err):
			http.Error(w, "preference storage full", http.StatusRequestEntityTooLarge)
		default:
			http.Error(w, "preference storage unavailable", http.StatusServiceUnavailable)
		}
		return
	}
	var data preferenceData
	if stored == "" {
		data = preferenceData{Profiles: map[string]siteProfile{}, Views: []savedView{}, Groups: []savedGroup{}, Rules: []savedCoverageRule{}}
	} else if !decodePreferences([]byte(stored), &data) || !data.valid() {
		http.Error(w, "invalid stored preferences", http.StatusServiceUnavailable)
		return
	}
	writeJSON(preferenceSnapshot{Version: version, Data: data})(w, r)
}
