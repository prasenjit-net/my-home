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
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
)

func TestVoiceTurnEchoesFinalTranscript(t *testing.T) {
	const transcript = "Test the kitchen lights."
	const apiKey = "test-key"
	pcm := []byte{1, 2, 3, 4}
	wav := []byte("RIFF\x00\x00\x00\x00WAVEfake wav")

	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("x-goog-api-key") != apiKey {
			t.Error("missing Gemini authentication header")
			http.Error(w, "missing key", http.StatusUnauthorized)
			return
		}

		if r.URL.Path == "/tts" {
			var payload struct {
				Store bool   `json:"store"`
				Model string `json:"model"`
				Input []struct {
					Content []struct {
						Text string `json:"text"`
					} `json:"content"`
				} `json:"input"`
			}
			if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
				t.Errorf("decode TTS request: %v", err)
				http.Error(w, "invalid body", http.StatusBadRequest)
				return
			}
			if r.Method != http.MethodPost || payload.Store || payload.Model != "gemini-3.8-flash-lite-tts" {
				t.Errorf("unexpected TTS request: %s %#v", r.Method, payload)
			}
			if len(payload.Input) != 1 || len(payload.Input[0].Content) != 1 || payload.Input[0].Content[0].Text != transcript {
				t.Errorf("TTS did not receive finalized transcript: %#v", payload.Input)
			}
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{"steps": []any{
				map[string]any{"type": "model_output", "content": []any{
					map[string]any{"type": "audio", "data": wav},
				}},
			}})
			return
		}

		live, err := websocket.Accept(w, r, nil)
		if err != nil {
			t.Errorf("accept Gemini Live connection: %v", err)
			return
		}
		defer live.CloseNow()

		ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
		defer cancel()
		var setup struct {
			Setup struct {
				Model string `json:"model"`
			} `json:"setup"`
		}
		if err := wsjson.Read(ctx, live, &setup); err != nil {
			t.Errorf("read Gemini setup: %v", err)
			return
		}
		if setup.Setup.Model != "models/gemini-transcribe-live-1" {
			t.Errorf("unexpected Live model: %q", setup.Setup.Model)
		}
		if err := wsjson.Write(ctx, live, json.RawMessage(`{"setupComplete":{}}`)); err != nil {
			t.Errorf("send setup acknowledgement: %v", err)
			return
		}

		inputs := make([]liveInput, 3)
		for i := range inputs {
			var message struct {
				Input liveInput `json:"realtimeInput"`
			}
			if err := wsjson.Read(ctx, live, &message); err != nil {
				t.Errorf("read Live input %d: %v", i, err)
				return
			}
			inputs[i] = message.Input
		}
		if inputs[0].ActivityStart == nil || inputs[2].ActivityEnd == nil {
			t.Error("expected start and end markers around the audio")
		}
		if audio := inputs[1].Audio; audio == nil || audio.MIMEType != pcmMIME || !bytes.Equal(audio.Data, pcm) {
			t.Errorf("unexpected audio frame: %#v", audio)
		}
		for _, message := range []string{
			`{"serverContent":{"interimInputTranscription":{"text":"Test the kitchen flight"}}}`,
			`{"serverContent":{"turnComplete":true}}`,
			`{"serverContent":{"inputTranscription":{"text":"Test the kitchen"}}}`,
			`{"serverContent":{"inputTranscription":{"text":"lights."}}}`,
		} {
			if err := wsjson.Write(ctx, live, json.RawMessage(message)); err != nil {
				t.Errorf("send transcript: %v", err)
				return
			}
		}
		_ = live.Close(websocket.StatusNormalClosure, "")
	}))
	defer upstream.Close()

	handler := New(apiKey, slog.New(slog.NewTextHandler(io.Discard, nil)))
	handler.liveURL = "ws" + strings.TrimPrefix(upstream.URL, "http") + "/live"
	handler.ttsURL = upstream.URL + "/tts"
	server := httptest.NewServer(http.HandlerFunc(handler.Turn))
	defer server.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	browser, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(server.URL, "http"), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer browser.CloseNow()

	var ready browserEvent
	if err := wsjson.Read(ctx, browser, &ready); err != nil || ready.Type != "ready" {
		t.Fatalf("wait for ready: %#v, %v", ready, err)
	}
	if err := browser.Write(ctx, websocket.MessageBinary, pcm); err != nil {
		t.Fatal(err)
	}
	if err := browser.Write(ctx, websocket.MessageText, []byte("stop")); err != nil {
		t.Fatal(err)
	}

	var heard, reply string
	for {
		kind, data, err := browser.Read(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if kind == websocket.MessageBinary {
			if heard != transcript || reply != transcript || !bytes.Equal(data, wav) {
				t.Errorf("unexpected echo: transcript %q, reply %q, audio %q", heard, reply, data)
			}
			return
		}
		var event browserEvent
		if err := json.Unmarshal(data, &event); err != nil {
			t.Fatal(err)
		}
		switch event.Type {
		case "transcript":
			heard = event.Text
		case "reply":
			reply = event.Text
		case "error":
			t.Fatal(event.Text)
		}
	}
}

func TestVoiceTurnRequiresKey(t *testing.T) {
	handler := New("", slog.New(slog.NewTextHandler(io.Discard, nil)))
	response := httptest.NewRecorder()
	handler.Turn(response, httptest.NewRequest(http.MethodGet, "/api/voice/turn", nil))
	if response.Code != http.StatusServiceUnavailable {
		t.Errorf("status = %d, want %d", response.Code, http.StatusServiceUnavailable)
	}
}
