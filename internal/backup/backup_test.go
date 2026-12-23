package backup

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/prasenjit-net/my-home/internal/auth"
	"github.com/prasenjit-net/my-home/internal/tasks"
)

const testPassword = "correct horse battery"

var testTime = time.Date(2026, 12, 21, 10, 30, 0, 0, time.UTC)

const deskDefinition = `{
  "schema_version": 1,
  "name": "Turn off the office desk light",
  "triggers": [{"id":"now","type":"immediate"}],
  "inputs": [{"id":"desk","type":"ha_state","entity_id":"light.office_desk_light","value_type":"string"}],
  "condition": {"op":"eq","input":"desk","value":"on"},
  "actions": [{"id":"off","type":"ha_service","service":"light.turn_off","targets":["light.office_desk_light"]}]
}`

// server is a live database as the server opens it, with its stores.
type server struct {
	path    string
	tasks   *tasks.Store
	users   *auth.Service
	manager *Manager
}

func newServer(t *testing.T) *server {
	t.Helper()
	path := filepath.Join(t.TempDir(), "data", "my-home.db")
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	taskStore, err := tasks.OpenStore(t.Context(), path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { taskStore.Close() })
	userStore, err := auth.OpenStore(t.Context(), path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { userStore.Close() })
	users, err := auth.NewService(auth.Options{Store: userStore})
	if err != nil {
		t.Fatal(err)
	}
	manager, err := Open(t.Context(), Options{Path: path, AppVersion: "v-test", Now: func() time.Time { return testTime }})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { manager.Close() })
	return &server{path: path, tasks: taskStore, users: users, manager: manager}
}

func (s *server) addUser(t *testing.T, name string, role auth.Role) auth.User {
	t.Helper()
	user, err := s.users.AddUser(t.Context(), name, "", role, testPassword, false)
	if err != nil {
		t.Fatal(err)
	}
	return user
}

func (s *server) signIn(t *testing.T, name string) {
	t.Helper()
	if _, _, err := s.users.Login(t.Context(), name, testPassword, auth.Client{}); err != nil {
		t.Fatal(err)
	}
}

func (s *server) addTask(t *testing.T, owner auth.User, key string) {
	t.Helper()
	definition, err := tasks.ParseDefinition([]byte(deskDefinition))
	if err != nil {
		t.Fatal(err)
	}
	creation := tasks.Creation{Definition: definition, OwnerID: owner.ID, SessionID: "session", OperationKey: key}
	if _, err := s.tasks.Create(t.Context(), creation, testTime, tasks.DefaultLateGrace,
		tasks.Snapshot{"desk": {Available: true, Value: "on"}}); err != nil {
		t.Fatal(err)
	}
}

func (s *server) count(t *testing.T, table string) int {
	t.Helper()
	var n int
	if err := s.manager.db.QueryRow(`SELECT COUNT(*) FROM ` + quote(table)).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// export makes a backup as the page and the command line do: a zip file.
func (s *server) export(t *testing.T) []byte {
	t.Helper()
	var buf bytes.Buffer
	if _, err := s.manager.Export(t.Context(), &buf, "alice", testTime); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// exportJSON makes a backup as the JSON file a zip file holds.
func (s *server) exportJSON(t *testing.T) []byte {
	t.Helper()
	var buf bytes.Buffer
	if _, err := Export(t.Context(), s.manager.db, &buf, Meta{CreatedBy: "alice", AppVersion: "v-test", Now: testTime}); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

type zipEntry struct{ name, body string }

func makeZip(t *testing.T, entries ...zipEntry) []byte {
	t.Helper()
	var buf bytes.Buffer
	archive := zip.NewWriter(&buf)
	for _, entry := range entries {
		file, err := archive.Create(entry.name)
		if err != nil {
			t.Fatal(err)
		}
		file.Write([]byte(entry.body))
	}
	if err := archive.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// unzip returns the one file a backup's zip file holds, checking its name.
func unzip(t *testing.T, data []byte) []byte {
	t.Helper()
	archive, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		t.Fatalf("backup is not a zip file: %v", err)
	}
	if len(archive.File) != 1 || !strings.HasPrefix(archive.File[0].Name, "my-home-backup-") && !strings.HasPrefix(archive.File[0].Name, "pre-restore-") ||
		!strings.HasSuffix(archive.File[0].Name, ".json") || archive.File[0].Method != zip.Deflate {
		t.Fatalf("zip entries = %+v", archive.File)
	}
	file, err := archive.File[0].Open()
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	body, err := io.ReadAll(file)
	if err != nil {
		t.Fatal(err)
	}
	return body
}

// populated is a server with two accounts, a session, and a task that has
// run once.
func populated(t *testing.T) *server {
	t.Helper()
	s := newServer(t)
	alice := s.addUser(t, "alice", auth.RoleAdmin)
	s.addUser(t, "carol", auth.RoleUser)
	s.signIn(t, "alice")
	s.addTask(t, alice, "one")
	return s
}

func decode(t *testing.T, data []byte) map[string]any {
	t.Helper()
	var doc map[string]any
	if err := json.Unmarshal(data, &doc); err != nil {
		t.Fatalf("backup is not JSON: %v\n%s", err, data)
	}
	return doc
}

func TestBackupRestoresIntoAnotherServer(t *testing.T) {
	source := populated(t)
	data := source.export(t)
	doc := decode(t, unzip(t, data))
	if doc["format"] != Format || doc["format_version"] != float64(FormatVersion) || doc["created_by"] != "alice" || doc["app_version"] != "v-test" {
		t.Fatalf("header = %v", doc)
	}
	tables := doc["tables"].(map[string]any)
	if _, ok := tables["sessions"]; ok {
		t.Fatal("a backup must not hold sessions")
	}
	if rows := tables["users"].([]any); len(rows) != 2 {
		t.Fatalf("users = %v", rows)
	}
	if rows := tables["runs"].([]any); len(rows) != 1 {
		t.Fatalf("runs = %v", rows)
	}

	target := newServer(t)
	target.addUser(t, "bob", auth.RoleAdmin)
	target.signIn(t, "bob")
	staged, err := target.manager.Stage(t.Context(), bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	if staged.Admins != 1 || staged.Summary.Counts["users"] != 2 || staged.Summary.CreatedBy != "alice" {
		t.Fatalf("staged = %+v", staged)
	}
	result, err := target.manager.Apply(t.Context(), staged, "bob")
	if err != nil || !result.Restored {
		t.Fatalf("apply = %+v, %v", result, err)
	}
	if staged.path != "" {
		t.Fatal("apply must discard the staging database")
	}

	if got := target.count(t, "sessions"); got != 0 {
		t.Fatalf("sessions after restore = %d", got)
	}
	if _, _, err := target.users.Login(t.Context(), "bob", testPassword, auth.Client{}); !errors.Is(err, auth.ErrInvalidCredentials) {
		t.Fatalf("bob must be gone, got %v", err)
	}
	target.signIn(t, "alice")
	restored := decode(t, unzip(t, target.export(t)))["tables"]
	if !reflect.DeepEqual(restored, tables) {
		t.Fatalf("restored tables differ:\n got %v\nwant %v", restored, tables)
	}

	copyData, err := os.ReadFile(result.SafetyCopy)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasSuffix(result.SafetyCopy, ".zip") || !strings.Contains(string(unzip(t, copyData)), `"username":"bob"`) {
		t.Fatalf("the safety copy must hold the replaced data:\n%s", copyData)
	}
	if info, _ := os.Stat(result.SafetyCopy); info.Mode().Perm() != 0o600 {
		t.Fatalf("safety copy mode = %v", info.Mode())
	}
}

func TestRestoreMigratesAnOlderBackup(t *testing.T) {
	ctx := t.Context()
	oldPath := filepath.Join(t.TempDir(), "old.db")
	old, err := openDB(oldPath, "foreign_keys(1)")
	if err != nil {
		t.Fatal(err)
	}
	defer old.Close()
	old.SetMaxOpenConns(1)
	// Task database version 6 has no templates or notifications yet.
	if err := tasks.MigrateTo(ctx, old, 6); err != nil {
		t.Fatal(err)
	}
	if err := auth.MigrateTo(ctx, old, 1); err != nil {
		t.Fatal(err)
	}
	hash, err := auth.HashPassword(testPassword)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := old.Exec(`INSERT INTO users (id, username, display_name, password_hash, role, created_at, updated_at, password_changed_at)
		VALUES ('usr_old', 'olga', 'Olga', ?, 'admin', '2025-01-01T00:00:00.000000000Z', '2025-01-01T00:00:00.000000000Z', '2025-01-01T00:00:00.000000000Z')`, hash); err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	if _, err := Export(ctx, old, &buf, Meta{CreatedBy: "olga", AppVersion: "v0.9.0", Now: testTime}); err != nil {
		t.Fatal(err)
	}
	if schema := decode(t, buf.Bytes())["schema"].(map[string]any); schema["tasks"] != float64(6) {
		t.Fatalf("schema = %v", schema)
	}

	target := newServer(t)
	staged, err := target.manager.Stage(ctx, &buf)
	if err != nil {
		t.Fatal(err)
	}
	if staged.Summary.Schema.Tasks != 6 || staged.Summary.Counts["task_templates"] == 0 {
		t.Fatalf("staged = %+v", staged.Summary)
	}
	if _, err := target.manager.Apply(ctx, staged, "test"); err != nil {
		t.Fatal(err)
	}
	target.signIn(t, "olga")
	if target.count(t, "task_templates") == 0 {
		t.Fatal("a restore must keep the built-in templates")
	}
}

func TestStageRefusesBadBackups(t *testing.T) {
	source := populated(t)
	valid := source.exportJSON(t)
	edit := func(change func(doc map[string]any)) string {
		doc := decode(t, valid)
		change(doc)
		data, err := json.Marshal(doc)
		if err != nil {
			t.Fatal(err)
		}
		return string(data)
	}
	tablesOf := func(doc map[string]any) map[string]any { return doc["tables"].(map[string]any) }
	firstUser := func(doc map[string]any) map[string]any { return tablesOf(doc)["users"].([]any)[0].(map[string]any) }

	cases := []struct {
		name, file, want string
	}{
		{"not JSON", "hello", "not valid JSON"},
		{"empty", "", "ends before"},
		{"a list", "[]", "not a my-home backup"},
		{"cut short", string(valid[:len(valid)/2]), "ends before"},
		{"another format", edit(func(d map[string]any) { d["format"] = "something-else" }), "not a my-home backup"},
		{"newer format", edit(func(d map[string]any) { d["format_version"] = 2 }), "format version 2"},
		{"newer schema", edit(func(d map[string]any) { d["schema"] = map[string]any{"tasks": 99, "auth": 1} }), "newer version of my-home"},
		{"no schema", edit(func(d map[string]any) { delete(d, "schema") }), "which database version"},
		{"no tables", edit(func(d map[string]any) { delete(d, "tables") }), "no tables"},
		{"tables first", `{"tables":{},"format":"my-home-backup","format_version":1,"schema":{"tasks":7,"auth":1}}`, "header comes after its tables"},
		{"unknown table", edit(func(d map[string]any) { tablesOf(d)["gadgets"] = []any{} }), "does not know: gadgets"},
		{"sessions", edit(func(d map[string]any) { tablesOf(d)["sessions"] = []any{} }), "never hold"},
		{"unknown column", edit(func(d map[string]any) { firstUser(d)["shoe_size"] = 9 }), "does not know: shoe_size"},
		{"bad value", edit(func(d map[string]any) { firstUser(d)["role"] = "owner" }), "CHECK constraint failed"},
		{"object value", edit(func(d map[string]any) { firstUser(d)["role"] = map[string]any{} }), "an object in its role column"},
		{"broken reference", edit(func(d map[string]any) { tablesOf(d)["tasks"] = []any{} }), "refers to a row"},
		{"trailing data", string(valid) + "{}", "more after"},
		{"damaged zip", "PK\x03\x04 this is not the rest of a zip file", "not a zip file"},
		{"empty zip", string(makeZip(t)), "holds no backup"},
		{"zip of two files", string(makeZip(t, zipEntry{"a.json", string(valid)}, zipEntry{"b.json", string(valid)})), "holds 2 files"},
		{"zip of a bad backup", string(makeZip(t, zipEntry{"backup.json", "not json"})), "not valid JSON"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			target := newServer(t)
			_, err := target.manager.Stage(t.Context(), strings.NewReader(tc.file))
			if !errors.Is(err, ErrInvalid) || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("err = %v, want ErrInvalid containing %q", err, tc.want)
			}
			if left := leftovers(target.manager.Dir()); len(left) != 0 {
				t.Fatalf("a refused backup left %v", left)
			}
		})
	}
}

func TestFailedRestoreChangesNothing(t *testing.T) {
	data := populated(t).export(t)
	target := newServer(t)
	target.addUser(t, "bob", auth.RoleAdmin)
	staged, err := target.manager.Stage(t.Context(), bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	// Break the staging database after its checks, so the copy into the
	// live one fails partway.
	broken, err := openDB(staged.path, "foreign_keys(0)")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := broken.Exec(`UPDATE runs SET occurrence_id = 999999`); err != nil {
		t.Fatal(err)
	}
	broken.Close()

	paused, resumed := 0, 0
	target.manager.opts.Pause = func(context.Context) (func() error, error) {
		paused++
		return func() error { resumed++; return nil }, nil
	}
	result, err := target.manager.Apply(t.Context(), staged, "bob")
	if err == nil || result.Restored {
		t.Fatalf("apply = %+v, %v; want a failure", result, err)
	}
	if paused != 1 || resumed != 1 {
		t.Fatalf("paused %d, resumed %d", paused, resumed)
	}
	if target.count(t, "users") != 1 || target.count(t, "runs") != 0 {
		t.Fatal("a failed restore must leave the live data as it was")
	}
	target.signIn(t, "bob")
	if _, err := os.Stat(result.SafetyCopy); err != nil {
		t.Fatalf("the safety copy must be saved before the restore starts: %v", err)
	}
}

func TestSafetyCopiesAreLimited(t *testing.T) {
	data := populated(t).export(t)
	target := newServer(t)
	now := testTime
	target.manager.opts.Now = func() time.Time { return now }
	for i := range safetyCopies + 2 {
		now = testTime.Add(time.Duration(i) * time.Minute)
		staged, err := target.manager.Stage(t.Context(), bytes.NewReader(data))
		if err != nil {
			t.Fatal(err)
		}
		if _, err := target.manager.Apply(t.Context(), staged, "test"); err != nil {
			t.Fatal(err)
		}
	}
	copies, _ := filepath.Glob(filepath.Join(target.manager.Dir(), "pre-restore-*.zip"))
	if len(copies) != safetyCopies || !strings.HasSuffix(copies[len(copies)-1], "pre-restore-20261221-103400.zip") {
		t.Fatalf("copies = %v", copies)
	}
}

func TestCurrentSaysWhenTheServerIsEmpty(t *testing.T) {
	s := newServer(t)
	alice := s.addUser(t, "alice", auth.RoleAdmin)
	state, err := s.manager.Current(t.Context(), alice.ID)
	if err != nil || !state.Empty {
		t.Fatalf("a server with only the restoring admin = %+v, %v", state, err)
	}
	carol := s.addUser(t, "carol", auth.RoleUser)
	if state, _ := s.manager.Current(t.Context(), alice.ID); state.Empty {
		t.Fatal("another account is data")
	}
	if state, _ := s.manager.Current(t.Context(), carol.ID); state.Empty {
		t.Fatal("the restoring account does not count only for itself")
	}

	s = newServer(t)
	alice = s.addUser(t, "alice", auth.RoleAdmin)
	s.addTask(t, alice, "one")
	if state, _ := s.manager.Current(t.Context(), alice.ID); state.Empty || state.Counts["tasks"] != 1 {
		t.Fatalf("a task is data: %+v", state)
	}
}

// TestBackedUpTables makes adding a table a decision: back it up, or list
// it in excluded.
func TestBackedUpTables(t *testing.T) {
	s := newServer(t)
	got, err := tables(t.Context(), s.manager.db, "main")
	if err != nil {
		t.Fatal(err)
	}
	want := []string{
		"acknowledgements", "home_assistant_users", "notifications", "occurrences", "run_progress", "runs", "step_attempts",
		"task_revisions", "task_templates", "tasks", "users",
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("backed-up tables = %v\nwant %v\nA new table must be added to this list or to excluded.", got, want)
	}
}

func TestLockDatabase(t *testing.T) {
	path := filepath.Join(t.TempDir(), "my-home.db")
	first, err := LockDatabase(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := LockDatabase(path); !errors.Is(err, ErrLocked) {
		t.Fatalf("second lock = %v, want ErrLocked", err)
	}
	if err := first.Release(); err != nil {
		t.Fatal(err)
	}
	again, err := LockDatabase(path)
	if err != nil {
		t.Fatalf("lock after release = %v", err)
	}
	again.Release()
}

func TestDescribe(t *testing.T) {
	if got := Describe(map[string]int{"users": 1, "tasks": 12, "runs": 4210}); got != "1 person, 12 tasks and 4,210 runs" {
		t.Fatal(got)
	}
	if got := Describe(nil); got != "0 people, 0 tasks and 0 runs" {
		t.Fatal(got)
	}
}

// my-home user add creates only the user tables, so a server never started
// has no task tables. Its backup still restores.
func TestBackupBeforeTheServerFirstStarted(t *testing.T) {
	path := filepath.Join(t.TempDir(), "my-home.db")
	userStore, err := auth.OpenStore(t.Context(), path)
	if err != nil {
		t.Fatal(err)
	}
	defer userStore.Close()
	users, _ := auth.NewService(auth.Options{Store: userStore})
	if _, err := users.AddUser(t.Context(), "alice", "", auth.RoleAdmin, testPassword, false); err != nil {
		t.Fatal(err)
	}
	manager, err := Open(t.Context(), Options{Path: path})
	if err != nil {
		t.Fatal(err)
	}
	defer manager.Close()
	var buf bytes.Buffer
	summary, err := manager.Export(t.Context(), &buf, "alice", testTime)
	if err != nil {
		t.Fatal(err)
	}
	if summary.Schema.Tasks != 0 || summary.Schema.Auth != auth.DatabaseVersion() {
		t.Fatalf("schema = %+v", summary.Schema)
	}
	target := newServer(t)
	staged, err := target.manager.Stage(t.Context(), &buf)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := target.manager.Apply(t.Context(), staged, "test"); err != nil {
		t.Fatal(err)
	}
	target.signIn(t, "alice")
}

// A zip file as macOS makes it holds extra entries beside the backup, and
// a backup may also be restored from the JSON file alone.
func TestStageAcceptsZipAndJSON(t *testing.T) {
	source := populated(t)
	plain := source.exportJSON(t)
	for name, data := range map[string][]byte{
		"zip":        source.export(t),
		"JSON":       plain,
		"macOS zip":  makeZip(t, zipEntry{"backup/", ""}, zipEntry{"backup/my-home-backup.json", string(plain)}, zipEntry{"__MACOSX/backup/._my-home-backup.json", "x"}, zipEntry{"backup/.DS_Store", "x"}),
		"stored zip": storedZip(t, plain),
	} {
		t.Run(name, func(t *testing.T) {
			target := newServer(t)
			staged, err := target.manager.Stage(t.Context(), bytes.NewReader(data))
			if err != nil {
				t.Fatal(err)
			}
			defer staged.Discard()
			if staged.Summary.Counts["users"] != 2 {
				t.Fatalf("staged = %+v", staged.Summary)
			}
			if left := leftovers(target.manager.Dir()); len(left) != 1 {
				t.Fatalf("only the staging database may stay, got %v", left)
			}
		})
	}
}

func storedZip(t *testing.T, body []byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	archive := zip.NewWriter(&buf)
	file, err := archive.CreateHeader(&zip.FileHeader{Name: "my-home-backup.json", Method: zip.Store})
	if err != nil {
		t.Fatal(err)
	}
	file.Write(body)
	archive.Close()
	return buf.Bytes()
}

// The command line restores from a file, which is unzipped in place.
func TestStageUnzipsAFileInPlace(t *testing.T) {
	path := filepath.Join(t.TempDir(), "backup.zip")
	if err := os.WriteFile(path, populated(t).export(t), 0o600); err != nil {
		t.Fatal(err)
	}
	file, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	target := newServer(t)
	staged, err := target.manager.Stage(t.Context(), file)
	if err != nil {
		t.Fatal(err)
	}
	defer staged.Discard()
	if matches, _ := filepath.Glob(filepath.Join(target.manager.Dir(), uploadPattern)); len(matches) != 0 {
		t.Fatalf("a file needs no copy, got %v", matches)
	}
}

func TestStageRefusesAZipBomb(t *testing.T) {
	plain := populated(t).exportJSON(t)
	defer func(limit int64) { maxUnzipped = limit }(maxUnzipped)
	maxUnzipped = int64(len(plain)) - 1
	target := newServer(t)
	_, err := target.manager.Stage(t.Context(), bytes.NewReader(makeZip(t, zipEntry{"backup.json", string(plain)})))
	if !errors.Is(err, ErrInvalid) || !strings.Contains(err.Error(), "unzipped") {
		t.Fatalf("err = %v", err)
	}
	maxUnzipped = int64(len(plain))
	staged, err := target.manager.Stage(t.Context(), bytes.NewReader(makeZip(t, zipEntry{"backup.json", string(plain)})))
	if err != nil {
		t.Fatalf("a backup exactly at the limit = %v", err)
	}
	staged.Discard()
	if left := leftovers(target.manager.Dir()); len(left) != 0 {
		t.Fatalf("left %v", left)
	}
}
