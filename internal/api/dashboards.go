package api

import (
	"encoding/json"
	"net/http"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"
)

var dashboardSlug = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,63}$`)

const maxDashboardTitle = 60

// dashboardManifest serves a web app manifest for one dashboard, so adding
// it to a tablet's home screen opens that dashboard full-screen in kiosk
// mode. Dashboards are defined in the UI's code, so the page passes its slug
// and title; the slug only ever becomes a path under /d/.
func dashboardManifest(w http.ResponseWriter, r *http.Request) {
	slug := r.URL.Query().Get("slug")
	if !dashboardSlug.MatchString(slug) {
		respondError(w, http.StatusBadRequest, "slug must be a dashboard slug, such as kitchen")
		return
	}
	title := cleanTitle(r.URL.Query().Get("title"))
	if title == "" {
		title = slug
	}
	shortName := title
	if utf8.RuneCountInString(shortName) > 12 {
		shortName = string([]rune(shortName)[:12])
	}
	manifest := map[string]any{
		"id":               "/d/" + slug,
		"name":             title,
		"short_name":       shortName,
		"start_url":        "/d/" + slug + "?kiosk",
		"scope":            "/d/" + slug,
		"display":          "fullscreen",
		"display_override": []string{"fullscreen", "standalone"},
		"orientation":      "any",
		"background_color": "#070a14",
		"theme_color":      "#070a14",
		"icons": []map[string]string{
			{"src": "/icons/icon-192.png", "sizes": "192x192", "type": "image/png"},
			{"src": "/icons/icon-512.png", "sizes": "512x512", "type": "image/png"},
			{"src": "/icons/icon-512.png", "sizes": "512x512", "type": "image/png", "purpose": "maskable"},
		},
	}
	w.Header().Set("Content-Type", "application/manifest+json")
	w.Header().Set("Cache-Control", "no-cache")
	_ = json.NewEncoder(w).Encode(manifest)
}

// cleanTitle keeps printable text and trims it to a home screen label.
func cleanTitle(raw string) string {
	title := strings.Map(func(r rune) rune {
		if unicode.IsPrint(r) {
			return r
		}
		return -1
	}, raw)
	title = strings.TrimSpace(title)
	if utf8.RuneCountInString(title) > maxDashboardTitle {
		title = strings.TrimSpace(string([]rune(title)[:maxDashboardTitle]))
	}
	return title
}
