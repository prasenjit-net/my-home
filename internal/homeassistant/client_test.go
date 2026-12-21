package homeassistant

import (
	"context"
	"errors"
	"net/http"
	"testing"
	"time"

	"github.com/prasenjit-net/my-home/internal/homeassistant/hatest"
)

func TestClientResyncsWithoutSynthesizingTransitions(t *testing.T) {
	fake := hatest.New(t)
	fake.SetState("binary_sensor.office_motion", "off", nil)
	client := startClient(t, fake)
	waitFor(t, "initial sync", client.Synced)
	events, unsubscribe := client.Subscribe(64)
	defer unsubscribe()

	fake.SetState("binary_sensor.office_motion", "on", nil)
	waitFor(t, "live update", func() bool {
		state, ok := client.State("binary_sensor.office_motion")
		return ok && state.State == "on"
	})

	// A change made while disconnected is picked up from the snapshot, but no
	// state_changed event is delivered for it. The cache stays unsynced until
	// the snapshot arrives.
	fake.HoldStates()
	connections := fake.Connections()
	fake.Drop()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if !fake.WaitConnections(ctx, connections+1) {
		t.Fatal("client did not reconnect")
	}
	fake.SetStateQuietly("binary_sensor.office_motion", "off", nil)
	waitFor(t, "connected", func() bool { return client.Status().Connected })
	if client.Synced() {
		t.Fatal("cache reported synced before the state snapshot arrived")
	}
	fake.ReleaseStates()
	waitFor(t, "resync", client.Synced)
	if state, _ := client.State("binary_sensor.office_motion"); state.State != "off" {
		t.Fatalf("resync state = %q", state.State)
	}

	changes := 0
	for {
		select {
		case event := <-events:
			if event.Type == "state_changed" {
				changes++
				if event.NewState == nil || event.NewState.State != "on" {
					t.Errorf("unexpected transition: %+v", event)
				}
			}
			continue
		default:
		}
		break
	}
	if changes != 1 {
		t.Fatalf("state_changed events = %d, want only the live change", changes)
	}
}

func TestCallServiceClassifiesFailures(t *testing.T) {
	fake := hatest.New(t)
	client := NewClient(fake.URL, hatest.Token, quietLogger())
	ctx := context.Background()
	if err := client.CallService(ctx, "light", "turn_on", map[string]any{"entity_id": []string{"light.desk"}}); err != nil {
		t.Fatal(err)
	}
	if fake.State("light.desk") != "on" {
		t.Fatal("service call did not reach Home Assistant")
	}

	var callErr *CallError
	fake.SetServiceStatus(http.StatusBadRequest)
	err := client.CallService(ctx, "light", "turn_off", map[string]any{"entity_id": "light.desk"})
	if !errors.As(err, &callErr) || !callErr.Definite || callErr.Status != http.StatusBadRequest {
		t.Fatalf("refused call: %#v", err)
	}

	fake.SetServiceStatus(0)
	fake.SetServiceDelay(time.Second)
	short, cancel := context.WithTimeout(ctx, 50*time.Millisecond)
	defer cancel()
	err = client.CallService(short, "light", "turn_off", map[string]any{"entity_id": "light.desk"})
	if !errors.As(err, &callErr) || callErr.Definite {
		t.Fatalf("timed out call must be ambiguous: %#v", err)
	}

	unreachable := NewClient("http://127.0.0.1:1", hatest.Token, quietLogger())
	err = unreachable.CallService(ctx, "light", "turn_off", map[string]any{"entity_id": "light.desk"})
	if !errors.As(err, &callErr) || !callErr.Definite {
		t.Fatalf("refused connection must be definite: %#v", err)
	}
	if err := client.CallService(ctx, "light/../x", "turn_off", nil); !errors.As(err, &callErr) || !callErr.Definite {
		t.Fatalf("invalid service name accepted: %v", err)
	}
}

func TestStatusSaysWhetherTheTokenIsAnAdmins(t *testing.T) {
	for _, admin := range []bool{false, true} {
		fake := hatest.New(t)
		fake.SetTokenAdmin(admin)
		client := startClient(t, fake)
		waitFor(t, "token user", func() bool { return client.Status().TokenIsAdmin != nil })
		status := client.Status()
		if *status.TokenIsAdmin != admin || status.TokenUser != "my-home" {
			t.Errorf("admin %v: status = %+v", admin, status)
		}
	}
}
