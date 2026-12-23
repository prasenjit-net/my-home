package homeassistant

import (
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

const dashboardsDir = "../../ui/src/dashboards"

// The UI files that call services, and the files that hold the entities they
// act on. A dashboard that starts calling services is added here, and its
// calls to dashboardCalls.
var (
	callingFiles = []string{"climate/zones.ts", "lights/lightState.ts"}
	entityFiles  = []string{"climate/zones.ts", "lights/rooms.ts", "lights/shortcuts.ts"}
)

var actedOnEntity = regexp.MustCompile(`'((?:light|scene|script|climate)\.[a-z0-9_]+)'`)

// TestDashboardCallsMatchTheDashboards keeps dashboardCalls and the UI in
// step: a light, scene, script or thermostat a dashboard shows is one the
// server lets it act on, and the server's list names nothing the dashboards
// no longer show.
func TestDashboardCallsMatchTheDashboards(t *testing.T) {
	var calling []string
	err := filepath.WalkDir(dashboardsDir, func(path string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return err
		}
		text, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		if strings.Contains(string(text), "callService(") {
			rel, _ := filepath.Rel(dashboardsDir, path)
			calling = append(calling, filepath.ToSlash(rel))
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	slices.Sort(calling)
	if !slices.Equal(calling, callingFiles) {
		t.Fatalf("dashboard files that call services = %v, want %v: list a new dashboard's calls in dashboardCalls", calling, callingFiles)
	}

	shown := map[string]bool{}
	for _, name := range entityFiles {
		text, err := os.ReadFile(filepath.Join(dashboardsDir, name))
		if err != nil {
			t.Fatal(err)
		}
		for _, match := range actedOnEntity.FindAllStringSubmatch(string(text), -1) {
			shown[match[1]] = true
		}
	}
	listed := map[string]bool{}
	for _, call := range dashboardCalls {
		for _, id := range call.entities {
			listed[id] = true
		}
	}
	for id := range shown {
		if !listed[id] {
			t.Errorf("%s is on a dashboard but not in dashboardCalls", id)
		}
	}
	for id := range listed {
		if !shown[id] {
			t.Errorf("%s is in dashboardCalls but on no dashboard", id)
		}
	}
}

// Every listed entity belongs to the domain of the service that acts on it.
func TestDashboardCallsAreWellFormed(t *testing.T) {
	for _, call := range dashboardCalls {
		domain, service, ok := strings.Cut(call.service, ".")
		if !ok || !serviceName.MatchString(domain) || !serviceName.MatchString(service) {
			t.Errorf("%q is not a service", call.service)
		}
		if len(call.entities) == 0 {
			t.Errorf("%s lists no entities", call.service)
		}
		for _, id := range call.entities {
			if !entityIDPattern.MatchString(id) || !strings.HasPrefix(id, domain+".") {
				t.Errorf("%s lists %q", call.service, id)
			}
		}
	}
}
