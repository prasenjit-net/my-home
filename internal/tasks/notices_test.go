package tasks

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// noticeHome fails light calls when lightErr is set and records notify calls
// separately, failing them when notifyErr is set.
type noticeHome struct {
	*fakeHome
	mu        sync.Mutex
	lightErr  error
	notifyErr error
	notices   []map[string]any
	services  []string
}

func (h *noticeHome) CallService(ctx context.Context, service string, targets []string, data map[string]any) error {
	if strings.HasPrefix(service, "notify.") {
		h.mu.Lock()
		defer h.mu.Unlock()
		h.notices = append(h.notices, map[string]any{"service": service, "targets": len(targets), "title": data["title"], "message": data["message"]})
		return h.notifyErr
	}
	h.mu.Lock()
	err := h.lightErr
	h.mu.Unlock()
	if err != nil {
		return err
	}
	return h.fakeHome.CallService(ctx, service, targets, data)
}

func (h *noticeHome) Services(context.Context) (map[string][]string, error) {
	return map[string][]string{"light": {"turn_on", "turn_off"}, "notify": h.services}, nil
}

func (h *noticeHome) sent() []map[string]any {
	h.mu.Lock()
	defer h.mu.Unlock()
	return append([]map[string]any(nil), h.notices...)
}

var allowNotices = Allowlist{
	Actions: allowLights.Actions, Entities: allowLights.Entities,
	Notifications: []string{"notify.mobile_app_*"},
}

func newNoticeFixture(t *testing.T, clock *testClock) (*Service, *Store, *noticeHome) {
	t.Helper()
	home := &noticeHome{
		fakeHome: newFakeHome(map[string]string{"light.porch": "off"}),
		services: []string{"persistent_notification", "mobile_app_phone"},
	}
	store := openTestStore(t, filepath.Join(t.TempDir(), "tasks.db"))
	t.Cleanup(func() { store.Close() })
	service, err := NewService(ServiceOptions{Store: store, Home: home, Allow: allowNotices, Now: clock.Now, SyncWait: 10 * time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	return service, store, home
}

func noticeRuntime(t *testing.T, store *Store, home Home, clock *testClock, allow Allowlist) *Runtime {
	t.Helper()
	runtime, err := NewRuntime(RuntimeOptions{
		Store: store, Home: home, Allow: allow, Now: clock.Now, AppURL: "http://home.test",
		Poll: 10 * time.Millisecond, Drain: 200 * time.Millisecond, SyncWait: 100 * time.Millisecond,
	})
	if err != nil {
		t.Fatal(err)
	}
	return runtime
}

const porchDefinition = `{
  "schema_version": 1,
  "name": "Porch light every minute",
  "triggers": [{"id":"tick","type":"interval","every":"1m"}],
  "actions": [{"id":"on","type":"ha_service","service":"light.turn_on","targets":["light.porch"]}],
  "stop": {"max_runs": 5},
  "on_problem": {"service": "notify.mobile_app_phone"}
}`

func TestOnProblemPreviewChecksAllowlistAndHomeAssistant(t *testing.T) {
	ctx := t.Context()
	service, _, _ := newNoticeFixture(t, &testClock{now: taskTestTime})
	cases := map[string]string{
		"notify.persistent_notification": "not in tasks.allowed_notifications",
		"notify.mobile_app_tablet":       "not a Home Assistant notify service; available: notify.mobile_app_phone",
		"light.turn_on":                  "must be a Home Assistant notify service",
	}
	for name, message := range cases {
		definition := strings.Replace(porchDefinition, "notify.mobile_app_phone", name, 1)
		preview := service.Preview(ctx, []byte(definition), "s", false)
		if preview.OK || len(preview.Errors) != 1 || preview.Errors[0].Path != "on_problem.service" || !strings.Contains(preview.Errors[0].Message, message) {
			t.Fatalf("%s: preview = %+v", name, preview.Errors)
		}
	}
	if preview := service.Preview(ctx, []byte(porchDefinition), "s", false); !preview.OK {
		t.Fatalf("allowed service: %+v", preview.Errors)
	}
	capabilities := service.Capabilities(ctx)
	if len(capabilities.NotifyServices) != 1 || capabilities.NotifyServices[0] != "notify.mobile_app_phone" {
		t.Fatalf("notify services = %v", capabilities.NotifyServices)
	}
}

func TestProblemNotificationsAreSentOnceAndQuieted(t *testing.T) {
	ctx := t.Context()
	clock := &testClock{now: taskTestTime}
	service, store, home := newNoticeFixture(t, clock)
	home.lightErr = errors.Join(ErrActionRejected, errors.New("refused"))
	created, err := service.Create(ctx, CreateRequest{Definition: []byte(porchDefinition), OwnerID: "o", SessionID: "s", OperationKey: "porch"})
	if err != nil {
		t.Fatal(err)
	}
	runtime := noticeRuntime(t, store, home, clock, allowNotices)
	if err := runtime.Start(ctx); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { runtime.Stop(context.Background()) })

	waitNotices := func(count int) []Notice {
		t.Helper()
		deadline := time.Now().Add(5 * time.Second)
		for {
			notices, err := store.Notices(ctx, created.Task.ID, 10)
			settled := err == nil && len(notices) == count
			for _, notice := range notices {
				settled = settled && notice.State != "pending" && notice.State != "sending"
			}
			if settled {
				return notices
			}
			if time.Now().After(deadline) {
				t.Fatalf("notices = %+v, %v", notices, err)
			}
			time.Sleep(5 * time.Millisecond)
		}
	}

	clock.Advance(time.Minute)
	runtime.Wake()
	notices := waitNotices(1)
	if notices[0].Kind != "failed" || notices[0].State != "sent" || notices[0].Service != "notify.mobile_app_phone" {
		t.Fatalf("first notice = %+v", notices[0])
	}
	sent := home.sent()
	if len(sent) != 1 || sent[0]["targets"] != 0 || sent[0]["title"] != "my-home task: Porch light every minute" ||
		!strings.Contains(sent[0]["message"].(string), "A run failed") ||
		!strings.HasSuffix(sent[0]["message"].(string), "http://home.test/tasks/"+created.Task.ID) {
		t.Fatalf("sent = %+v", sent)
	}

	// The next failure within the hour is recorded but not sent.
	clock.Advance(time.Minute)
	runtime.Wake()
	notices = waitNotices(2)
	if notices[0].State != "suppressed" || len(home.sent()) != 1 {
		t.Fatalf("second notice = %+v, sent %d", notices[0], len(home.sent()))
	}

	// After the quiet hour, a failed notify call is recorded and not retried.
	runtime.Stop(ctx)
	home.mu.Lock()
	home.notifyErr = errors.New("HTTP 500")
	home.mu.Unlock()
	clock.Advance(noticeQuiet + time.Minute)
	runtime = noticeRuntime(t, store, home, clock, allowNotices)
	if err := runtime.Start(ctx); err != nil {
		t.Fatal(err)
	}
	defer runtime.Stop(context.Background())
	notices = waitNotices(3)
	if notices[0].Kind != "missed" || notices[0].State != "failed" || notices[0].Error != "HTTP 500" {
		t.Fatalf("missed notice = %+v", notices)
	}
	attempts := len(home.sent())
	runtime.deliverNotices(ctx)
	if len(home.sent()) != attempts {
		t.Fatalf("a failed notification was retried: %d → %d", attempts, len(home.sent()))
	}
	detail, err := service.Get(ctx, created.Task.ID, 5)
	if err != nil || len(detail.Notifications) != 3 {
		t.Fatalf("detail notifications = %+v, %v", detail.Notifications, err)
	}
}

func TestNoticesForBlockedTasksRefusalAndRecovery(t *testing.T) {
	ctx := t.Context()
	clock := &testClock{now: taskTestTime}
	service, store, home := newNoticeFixture(t, clock)
	created, err := service.Create(ctx, CreateRequest{Definition: []byte(porchDefinition), OwnerID: "o", SessionID: "s", OperationKey: "porch"})
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Block(ctx, created.Task.ID, "light.porch was removed", clock.Now()); err != nil {
		t.Fatal(err)
	}
	// The allowlist was narrowed after the task was created.
	runtime := noticeRuntime(t, store, home, clock, allowLights)
	runtime.deliverNotices(ctx)
	notices, err := store.Notices(ctx, created.Task.ID, 10)
	if err != nil || len(notices) != 1 || notices[0].Kind != "blocked" || notices[0].Detail != "light.porch was removed" ||
		notices[0].State != "refused" || !strings.Contains(notices[0].Error, "tasks.allowed_notifications") || len(home.sent()) != 0 {
		t.Fatalf("notices = %+v, %v", notices, err)
	}

	// A notification claimed by a process that died is failed, not resent.
	if _, err := store.writer.ExecContext(ctx, `UPDATE notifications SET state = 'sending'`); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Recover(ctx, "next-boot", clock.Now()); err != nil {
		t.Fatal(err)
	}
	notices, _ = store.Notices(ctx, created.Task.ID, 10)
	if notices[0].State != "failed" || !strings.Contains(notices[0].Error, "not retried") {
		t.Fatalf("recovered notice = %+v", notices[0])
	}

	// A task without on_problem records nothing.
	plain := strings.Replace(porchDefinition, `,
  "on_problem": {"service": "notify.mobile_app_phone"}`, "", 1)
	other, err := service.Create(ctx, CreateRequest{Definition: []byte(plain), OwnerID: "o", SessionID: "s2", OperationKey: "plain"})
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Block(ctx, other.Task.ID, "gone", clock.Now()); err != nil {
		t.Fatal(err)
	}
	if notices, _ := store.Notices(ctx, other.Task.ID, 10); len(notices) != 0 {
		t.Fatalf("plain task notices = %+v", notices)
	}
}
