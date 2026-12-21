package server

import (
	"bufio"
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// A dashboard sees the current state, changes a device, sees the change
// arrive on its stream, and does not hold up a graceful shutdown.
func TestDashboardStreamAndControlThroughTheServer(t *testing.T) {
	h := newHarness(t, http.NotFoundHandler())
	server := httptest.NewUnstartedServer(h.router)
	server.Config.WriteTimeout = 300 * time.Millisecond
	server.Config.RegisterOnShutdown(h.app.BeginShutdown)
	server.Start()
	t.Cleanup(server.Close)

	streamRequest, _ := http.NewRequest(http.MethodGet, server.URL+"/api/home/stream?entities=light.office_desk_light", nil)
	streamRequest.AddCookie(h.cookie)
	response, err := server.Client().Do(streamRequest)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	lines := make(chan string, 64)
	go func() {
		defer close(lines)
		scanner := bufio.NewScanner(response.Body)
		scanner.Buffer(make([]byte, 0, 64<<10), 4<<20)
		for scanner.Scan() {
			lines <- scanner.Text()
		}
	}()
	waitLine := func(what string, match func(string) bool) {
		t.Helper()
		timeout := time.After(5 * time.Second)
		for {
			select {
			case line, ok := <-lines:
				if !ok {
					t.Fatalf("stream ended waiting for %s", what)
				}
				if match(line) {
					return
				}
			case <-timeout:
				t.Fatalf("timed out waiting for %s", what)
			}
		}
	}
	waitLine("snapshot", func(line string) bool {
		return strings.HasPrefix(line, "data: ") && strings.Contains(line, `"states":[{"entity_id":"light.office_desk_light","state":"on"`)
	})

	call := func(site string) int {
		t.Helper()
		request, _ := http.NewRequest(http.MethodPost, server.URL+"/api/home/services/light/turn_off", strings.NewReader(`{"entity_id":"light.office_desk_light"}`))
		request.Header.Set("Content-Type", "application/json")
		request.Header.Set("Sec-Fetch-Site", site)
		request.AddCookie(h.cookie)
		response, err := server.Client().Do(request)
		if err != nil {
			t.Fatal(err)
		}
		response.Body.Close()
		return response.StatusCode
	}
	if status := call("cross-site"); status != http.StatusForbidden {
		t.Fatalf("cross-site call: status %d, want 403", status)
	}
	if calls := h.fake.Calls(); len(calls) != 0 {
		t.Fatalf("cross-site call reached Home Assistant: %+v", calls)
	}

	// Past the server's write timeout, the stream still delivers.
	time.Sleep(500 * time.Millisecond)
	if status := call("same-origin"); status != http.StatusOK {
		t.Fatalf("same-origin call: status %d", status)
	}
	waitLine("the change", func(line string) bool {
		return strings.HasPrefix(line, "data: ") && strings.Contains(line, `"state":"off"`)
	})

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if err := server.Config.Shutdown(ctx); err != nil {
		t.Fatalf("shutdown waited on the open stream: %v", err)
	}
}
