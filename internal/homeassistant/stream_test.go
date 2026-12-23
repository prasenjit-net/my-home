package homeassistant

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/prasenjit-net/my-home/internal/homeassistant/hatest"
)

type sseEvent struct {
	name, data string
}

// openStream connects to a stream handler served over real HTTP, so writes
// are flushed and timeouts apply as they would in production.
func openStream(t *testing.T, handler http.Handler, query string, configure func(*http.Server)) (<-chan sseEvent, *http.Response) {
	t.Helper()
	server := httptest.NewUnstartedServer(handler)
	if configure != nil {
		configure(server.Config)
	}
	server.Start()
	t.Cleanup(server.Close)
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	request, _ := http.NewRequestWithContext(ctx, http.MethodGet, server.URL+"/api/home/stream"+query, nil)
	response, err := server.Client().Do(request)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { response.Body.Close() })
	events := make(chan sseEvent, 64)
	go func() {
		defer close(events)
		scanner := bufio.NewScanner(response.Body)
		scanner.Buffer(make([]byte, 0, 64<<10), 4<<20)
		var event sseEvent
		for scanner.Scan() {
			line := scanner.Text()
			switch {
			case line == "":
				if event.name != "" {
					events <- event
				}
				event = sseEvent{}
			case strings.HasPrefix(line, "event: "):
				event.name = strings.TrimPrefix(line, "event: ")
			case strings.HasPrefix(line, "data: "):
				event.data = strings.TrimPrefix(line, "data: ")
			}
		}
	}()
	return events, response
}

func nextEvent(t *testing.T, events <-chan sseEvent) sseEvent {
	t.Helper()
	select {
	case event, ok := <-events:
		if !ok {
			t.Fatal("stream ended")
		}
		return event
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for a stream event")
	}
	return sseEvent{}
}

// nextNamed skips events with other names, such as status changes.
func nextNamed(t *testing.T, events <-chan sseEvent, name string) sseEvent {
	t.Helper()
	for {
		if event := nextEvent(t, events); event.name == name {
			return event
		}
	}
}

func decode[T any](t *testing.T, event sseEvent) T {
	t.Helper()
	var value T
	if err := json.Unmarshal([]byte(event.data), &value); err != nil {
		t.Fatalf("decode %s %q: %v", event.name, event.data, err)
	}
	return value
}

func TestStreamSendsSnapshotThenFilteredChanges(t *testing.T) {
	fake := hatest.New(t)
	fake.SetState("light.kitchen", "on", map[string]any{"brightness": 200})
	fake.SetState("sensor.hall_temperature", "21.5", nil)
	client := startClient(t, fake)
	waitFor(t, "initial sync", client.Synced)

	handler := NewStreamHandler(client, quietLogger(), StreamOptions{Build: "test-build"})
	events, response := openStream(t, handler, "?entities=light.kitchen,switch.missing", nil)
	if got := response.Header.Get("Content-Type"); got != streamContentType {
		t.Fatalf("Content-Type = %q", got)
	}

	snapshot := decode[Snapshot](t, nextEvent(t, events))
	if snapshot.Build != "test-build" || !snapshot.Status.Synced {
		t.Fatalf("snapshot = %+v", snapshot)
	}
	if len(snapshot.States) != 1 || snapshot.States[0].EntityID != "light.kitchen" || snapshot.States[0].State != "on" {
		t.Fatalf("snapshot states = %+v", snapshot.States)
	}

	fake.SetState("sensor.hall_temperature", "22", nil)
	fake.SetState("light.kitchen", "off", nil)
	change := decode[StateChange](t, nextEvent(t, events))
	if change.EntityID != "light.kitchen" || change.State == nil || change.State.State != "off" {
		t.Fatalf("change = %+v; the filtered sensor must not be sent", change)
	}
}

func TestStreamResendsSnapshotAfterResync(t *testing.T) {
	fake := hatest.New(t)
	fake.SetState("light.kitchen", "on", nil)
	client := startClient(t, fake)
	waitFor(t, "initial sync", client.Synced)
	events, _ := openStream(t, NewStreamHandler(client, quietLogger(), StreamOptions{}), "?entities=light.kitchen", nil)
	nextNamed(t, events, "snapshot")

	// A change made while disconnected arrives only in the resync, never as
	// a state_changed event, so the browser needs a whole new snapshot.
	fake.HoldStates()
	connections := fake.Connections()
	fake.Drop()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if !fake.WaitConnections(ctx, connections+1) {
		t.Fatal("client did not reconnect")
	}
	fake.SetStateQuietly("light.kitchen", "off", nil)
	fake.ReleaseStates()

	for {
		event := nextEvent(t, events)
		if event.name == "state" {
			t.Fatalf("unexpected state event during resync: %s", event.data)
		}
		if event.name != "snapshot" {
			continue
		}
		snapshot := decode[Snapshot](t, event)
		if !snapshot.Status.Synced || len(snapshot.States) != 1 || snapshot.States[0].State != "off" {
			t.Fatalf("resync snapshot = %+v", snapshot)
		}
		return
	}
}

func TestStreamOutlivesWriteTimeout(t *testing.T) {
	fake := hatest.New(t)
	fake.SetState("light.kitchen", "on", nil)
	client := startClient(t, fake)
	waitFor(t, "initial sync", client.Synced)
	handler := NewStreamHandler(client, quietLogger(), StreamOptions{Heartbeat: 50 * time.Millisecond})
	events, _ := openStream(t, handler, "?entities=light.kitchen", func(server *http.Server) { server.WriteTimeout = 200 * time.Millisecond })
	nextNamed(t, events, "snapshot")

	time.Sleep(500 * time.Millisecond)
	fake.SetState("light.kitchen", "off", nil)
	change := decode[StateChange](t, nextNamed(t, events, "state"))
	if change.State == nil || change.State.State != "off" {
		t.Fatalf("change after the write timeout = %+v", change)
	}
}

func TestStreamEndsWhenServerStops(t *testing.T) {
	fake := hatest.New(t)
	client := startClient(t, fake)
	waitFor(t, "initial sync", client.Synced)
	done := make(chan struct{})
	events, _ := openStream(t, NewStreamHandler(client, quietLogger(), StreamOptions{Done: done}), "?entities=light.kitchen", nil)
	nextNamed(t, events, "snapshot")
	close(done)
	select {
	case event, ok := <-events:
		if ok {
			t.Fatalf("unexpected event after shutdown: %+v", event)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("stream stayed open after shutdown began")
	}
}

func TestStreamRejectsAMissingOrMalformedFilter(t *testing.T) {
	handler := NewStreamHandler(NewClient("", "", quietLogger()), quietLogger(), StreamOptions{})
	for _, query := range []string{"", "?entities=", "?entities=kitchen", "?entities=light.kitchen,Light.Hall", "?entities=,"} {
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/api/home/stream"+query, nil))
		if response.Code != http.StatusBadRequest {
			t.Errorf("%s: status %d, want 400", query, response.Code)
		}
	}
}

func TestStreamNeverMovesAnEntityBackwards(t *testing.T) {
	recorder := httptest.NewRecorder()
	s := &stream{w: recorder, control: http.NewResponseController(recorder), filter: entityFilter{"light.kitchen": true}}
	newer := time.Date(2026, 12, 1, 0, 0, 2, 0, time.UTC)
	older, newest := newer.Add(-time.Second), newer.Add(time.Second)
	if err := s.snapshot("", Status{}, []State{{EntityID: "light.kitchen", State: "on", LastUpdated: newer}}); err != nil {
		t.Fatal(err)
	}
	recorder.Body.Reset()

	// Events queued before the snapshot was read are older than it.
	stale := Event{Type: "state_changed", EntityID: "light.kitchen", NewState: &State{State: "off", LastUpdated: older}}
	removed := Event{Type: "state_changed", EntityID: "light.kitchen", TimeFired: older.Format(time.RFC3339Nano)}
	for _, event := range []Event{stale, removed} {
		if err := s.change(event); err != nil {
			t.Fatal(err)
		}
	}
	if recorder.Body.Len() != 0 {
		t.Fatalf("stale events were sent: %s", recorder.Body.String())
	}

	fresh := Event{Type: "state_changed", EntityID: "light.kitchen", NewState: &State{State: "off", LastUpdated: newest}}
	if err := s.change(fresh); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(recorder.Body.String(), `"state":"off"`) {
		t.Fatalf("fresh event not sent: %s", recorder.Body.String())
	}
	if fresh.NewState.EntityID != "" {
		t.Fatal("the shared event was changed")
	}
	_, _ = io.Copy(io.Discard, recorder.Body)
}
