package voice

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"

	"github.com/prasenjit-net/my-home/internal/agent"
	"github.com/prasenjit-net/my-home/internal/auth"
)

const testKey = "test-key"

var wav = []byte("RIFF\x00\x00\x00\x00WAVEfake wav")

// fakeGemini transcribes an utterance as the text of its audio bytes, with
// NUL bytes as silence, and records what it was asked to speak.
type fakeGemini struct {
	t      *testing.T
	mu     sync.Mutex
	spoken []string
}

func (g *fakeGemini) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	t := g.t
	if r.Header.Get("x-goog-api-key") != testKey {
		t.Error("missing Gemini authentication header")
		http.Error(w, "missing key", http.StatusUnauthorized)
		return
	}
	if r.URL.Path == "/tts" {
		var payload struct {
			Model string `json:"model"`
			Input []struct {
				Content []struct {
					Text string `json:"text"`
				} `json:"content"`
			} `json:"input"`
		}
		if err := json.NewDecoder(r.Body).Decode(&payload); err != nil || payload.Model != "gemini-3.8-flash-lite-tts" || len(payload.Input) != 1 {
			t.Errorf("unexpected TTS request: %#v, %v", payload, err)
			return
		}
		g.mu.Lock()
		g.spoken = append(g.spoken, payload.Input[0].Content[0].Text)
		g.mu.Unlock()
		_ = json.NewEncoder(w).Encode(map[string]any{"steps": []any{
			map[string]any{"type": "model_output", "content": []any{map[string]any{"type": "audio", "data": wav}}},
		}})
		return
	}

	live, err := websocket.Accept(w, r, nil)
	if err != nil {
		t.Errorf("accept Gemini Live connection: %v", err)
		return
	}
	defer live.CloseNow()
	ctx := r.Context()
	var setup struct {
		Setup struct {
			Model string `json:"model"`
		} `json:"setup"`
	}
	if err := wsjson.Read(ctx, live, &setup); err != nil || setup.Setup.Model != "models/gemini-transcribe-live-1" {
		t.Errorf("unexpected Live setup: %#v, %v", setup, err)
		return
	}
	if err := wsjson.Write(ctx, live, json.RawMessage(`{"setupComplete":{}}`)); err != nil {
		return
	}

	var audio []byte
	started := false
	for {
		var message struct {
			Input liveInput `json:"realtimeInput"`
		}
		if err := wsjson.Read(ctx, live, &message); err != nil {
			return // the utterance was cancelled
		}
		switch {
		case message.Input.ActivityStart != nil:
			started = true
		case message.Input.Audio != nil:
			if !started || message.Input.Audio.MIMEType != pcmMIME {
				t.Errorf("audio before the activity start: %#v", message.Input)
			}
			audio = append(audio, message.Input.Audio.Data...)
		}
		if message.Input.ActivityEnd != nil {
			break
		}
	}
	text := strings.TrimSpace(string(bytes.ReplaceAll(audio, []byte{0}, nil)))
	messages := []string{`{"serverContent":{"interimInputTranscription":{"text":"…"}}}`, `{"serverContent":{"turnComplete":true}}`}
	if text != "" {
		encoded, _ := json.Marshal(text)
		messages = append(messages, `{"serverContent":{"inputTranscription":{"text":`+string(encoded)+`}}}`)
	}
	for _, message := range messages {
		if err := wsjson.Write(ctx, live, json.RawMessage(message)); err != nil {
			return
		}
	}
	_ = live.Close(websocket.StatusNormalClosure, "")
}

func (g *fakeGemini) said() []string {
	g.mu.Lock()
	defer g.mu.Unlock()
	return append([]string(nil), g.spoken...)
}

type fakeAgent struct {
	setupErr string
	mu       sync.Mutex
	heard    []string
	// block, when set, holds each answer until the turn is cancelled.
	block     bool
	cancelled chan struct{}
}

func (a *fakeAgent) SetupError() string { return a.setupErr }

func (a *fakeAgent) HasSession(owner, id string) bool {
	return owner == "usr_owner" && id == "session-1"
}

func (a *fakeAgent) Reply(ctx context.Context, owner, id, text string) (agent.Message, error) {
	a.mu.Lock()
	a.heard = append(a.heard, text)
	a.mu.Unlock()
	if a.block {
		<-ctx.Done()
		close(a.cancelled)
		return agent.Message{}, ctx.Err()
	}
	return agent.Message{Role: "assistant", Text: "**Done**: turned off light.office_desk for “" + text + "”."}, nil
}

func newConversationServer(t *testing.T, assistant *fakeAgent) (*httptest.Server, *fakeGemini) {
	t.Helper()
	gemini := &fakeGemini{t: t}
	upstream := httptest.NewServer(gemini)
	t.Cleanup(upstream.Close)
	handler := New(testKey, assistant, slog.New(slog.NewTextHandler(io.Discard, nil)))
	handler.liveURL = "ws" + strings.TrimPrefix(upstream.URL, "http") + "/live"
	handler.ttsURL = upstream.URL + "/tts"
	server := httptest.NewServer(signedIn("usr_owner", handler.Conversation))
	t.Cleanup(server.Close)
	return server, gemini
}

func dialConversation(t *testing.T, ctx context.Context, server *httptest.Server) *websocket.Conn {
	t.Helper()
	browser, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(server.URL, "http")+"?session=session-1", nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { browser.CloseNow() })
	if event := readEvent(t, ctx, browser); event.Type != "ready" {
		t.Fatalf("first event = %#v", event)
	}
	return browser
}

func say(t *testing.T, ctx context.Context, browser *websocket.Conn, frames ...string) {
	t.Helper()
	write := func(kind websocket.MessageType, data string) {
		if err := browser.Write(ctx, kind, []byte(data)); err != nil {
			t.Fatal(err)
		}
	}
	write(websocket.MessageText, startMessage)
	for _, frame := range frames {
		write(websocket.MessageBinary, frame)
	}
	write(websocket.MessageText, endMessage)
}

func readEvent(t *testing.T, ctx context.Context, browser *websocket.Conn) browserEvent {
	t.Helper()
	kind, data, err := browser.Read(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if kind == websocket.MessageBinary {
		return browserEvent{Type: "audio", Text: string(data)}
	}
	var event browserEvent
	if err := json.Unmarshal(data, &event); err != nil {
		t.Fatal(err)
	}
	return event
}

// until reads events until one of the given type, skipping transcripts.
func until(t *testing.T, ctx context.Context, browser *websocket.Conn, kind string) browserEvent {
	t.Helper()
	for {
		event := readEvent(t, ctx, browser)
		switch event.Type {
		case kind:
			return event
		case "transcript":
		default:
			t.Fatalf("waiting for %s, got %#v", kind, event)
		}
	}
}

func TestConversationAnswersEachUtterance(t *testing.T) {
	assistant := &fakeAgent{}
	server, gemini := newConversationServer(t, assistant)
	ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
	defer cancel()
	browser := dialConversation(t, ctx, server)

	for _, utterance := range []string{"turn off the desk.", "thanks!!"} {
		say(t, ctx, browser, utterance[:6], utterance[6:])
		if heard := until(t, ctx, browser, "heard"); heard.Text != utterance {
			t.Fatalf("heard %q, want %q", heard.Text, utterance)
		}
		if reply := until(t, ctx, browser, "reply"); !strings.Contains(reply.Text, "**Done**") {
			t.Fatalf("reply = %q", reply.Text)
		}
		if audio := readEvent(t, ctx, browser); audio.Type != "audio" || audio.Text != string(wav) {
			t.Fatalf("expected the spoken reply, got %#v", audio)
		}
	}
	if got := strings.Join(assistant.heard, "|"); got != "turn off the desk.|thanks!!" {
		t.Errorf("agent heard %q", got)
	}
	if said := gemini.said(); len(said) != 2 || said[0] != "Done: turned off light.office desk for “turn off the desk.”." {
		t.Errorf("synthesized %q", said)
	}
}

func TestConversationIgnoresSilenceAndInterruptsAnswers(t *testing.T) {
	assistant := &fakeAgent{block: true, cancelled: make(chan struct{})}
	server, _ := newConversationServer(t, assistant)
	ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
	defer cancel()
	browser := dialConversation(t, ctx, server)

	say(t, ctx, browser, "\x00\x00\x00\x00")
	until(t, ctx, browser, "ignored")

	say(t, ctx, browser, "lights on!")
	until(t, ctx, browser, "heard")
	// Cancelling stops the answer in progress.
	if err := browser.Write(ctx, websocket.MessageText, []byte(cancelMessage)); err != nil {
		t.Fatal(err)
	}
	select {
	case <-assistant.cancelled:
	case <-ctx.Done():
		t.Fatal("cancelling did not stop the agent turn")
	}
}

func TestConversationRequiresSetupAndSession(t *testing.T) {
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	cases := []struct {
		name  string
		key   string
		agent *fakeAgent
		user  string
		want  int
	}{
		{"no Gemini key", "", &fakeAgent{}, "usr_owner", http.StatusServiceUnavailable},
		{"agent not set up", testKey, &fakeAgent{setupErr: "Set OPENAI_API_KEY."}, "usr_owner", http.StatusServiceUnavailable},
		{"another owner's session", testKey, &fakeAgent{}, "usr_someone_else", http.StatusNotFound},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			request := httptest.NewRequest(http.MethodGet, "/api/voice/conversation?session=session-1", nil)
			response := httptest.NewRecorder()
			signedIn(tc.user, New(tc.key, tc.agent, logger).Conversation)(response, request)
			if response.Code != tc.want {
				t.Errorf("status = %d, want %d", response.Code, tc.want)
			}
		})
	}

	status := httptest.NewRecorder()
	New("", &fakeAgent{}, logger).Status(status, httptest.NewRequest(http.MethodGet, "/api/voice/status", nil))
	if !strings.Contains(status.Body.String(), `"configured":false`) || !strings.Contains(status.Body.String(), "GEMINI_API_KEY") {
		t.Errorf("status = %s", status.Body)
	}
}

func TestSpeakableReadsLikeSpeech(t *testing.T) {
	if got := speakable("## Done\n* Turned off `light.office_desk`, see https://example.test/x"); got != "Done Turned off light.office desk, see a link" {
		t.Errorf("speakable = %q", got)
	}
	long := strings.Repeat("This is a sentence. ", 60)
	got := speakable(long)
	if !strings.HasSuffix(got, "sentence. The rest is in the Agent page.") || len([]rune(got)) > maxSpokenRunes+40 {
		t.Errorf("long reply spoken as %q", got)
	}
}

// signedIn serves handler as the user id, as auth.RequireUser would after
// sign-in.
func signedIn(id string, handler http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		handler(w, r.WithContext(auth.WithUser(r.Context(), auth.User{ID: id}, "session")))
	}
}
