package voice

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
)

const maxRecordingSeconds = 20

type Handler struct {
	apiKey string
	logger *slog.Logger

	liveURL string
	ttsURL  string
	client  *http.Client
}

type browserEvent struct {
	Type string `json:"type"`
	Text string `json:"text,omitempty"`
}

func New(apiKey string, logger *slog.Logger) *Handler {
	return &Handler{
		apiKey:  strings.TrimSpace(apiKey),
		logger:  logger,
		liveURL: liveEndpoint,
		ttsURL:  ttsEndpoint,
		client: &http.Client{
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
	}
}

func (h *Handler) Status(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	_ = json.NewEncoder(w).Encode(struct {
		Configured          bool `json:"configured"`
		MaxRecordingSeconds int  `json:"maxRecordingSeconds"`
	}{h.apiKey != "", maxRecordingSeconds})
}

func (h *Handler) Turn(w http.ResponseWriter, r *http.Request) {
	if h.apiKey == "" {
		http.Error(w, "Set GEMINI_API_KEY on the server to enable voice.", http.StatusServiceUnavailable)
		return
	}

	browser, err := websocket.Accept(w, r, nil)
	if err != nil {
		return
	}
	defer browser.CloseNow()
	browser.SetReadLimit(4096)

	ctx, cancel := context.WithTimeout(r.Context(), 55*time.Second)
	defer cancel()

	if err := h.runTurn(ctx, browser); err != nil {
		if websocket.CloseStatus(err) == websocket.StatusNormalClosure || errors.Is(err, context.Canceled) {
			return
		}
		h.logger.Warn("voice turn failed", "error", err)
		message := "The voice turn failed. Check the server logs or try again."
		switch {
		case errors.Is(err, errNoSpeech):
			message = "No speech was detected. Try another recording."
		case errors.Is(err, context.DeadlineExceeded):
			message = "The voice turn timed out. Try another recording."
		case errors.Is(err, errAudioLimit):
			message = "The recording exceeded the time limit. Try a shorter recording."
		}
		writeCtx, stop := context.WithTimeout(r.Context(), time.Second)
		defer stop()
		_ = wsjson.Write(writeCtx, browser, browserEvent{Type: "error", Text: message})
	}

	_ = browser.Close(websocket.StatusNormalClosure, "")
}

func (h *Handler) runTurn(ctx context.Context, browser *websocket.Conn) error {
	live, err := h.openTranscription(ctx)
	if err != nil {
		return err
	}
	defer live.CloseNow()

	if err := sendLiveInput(ctx, live, liveInput{ActivityStart: &struct{}{}}); err != nil {
		return err
	}
	if err := wsjson.Write(ctx, browser, browserEvent{Type: "ready"}); err != nil {
		return err
	}

	// Gemini can stream transcript updates while the browser is still sending audio.
	type transcription struct {
		text string
		err  error
	}
	done := make(chan transcription, 1)
	go func() {
		text, err := relayTranscript(ctx, live, browser)
		done <- transcription{text: text, err: err}
	}()
	if err := streamAudio(ctx, browser, live); err != nil {
		return err
	}

	playbackCtx := browser.CloseRead(ctx)
	var transcript transcription
	select {
	case transcript = <-done:
		if transcript.err != nil {
			return transcript.err
		}
	case <-playbackCtx.Done():
		return playbackCtx.Err()
	}
	_ = live.CloseNow()

	audio, err := h.speak(playbackCtx, transcript.text)
	if err != nil {
		return err
	}
	if err := wsjson.Write(playbackCtx, browser, browserEvent{Type: "reply", Text: transcript.text}); err != nil {
		return err
	}
	return browser.Write(playbackCtx, websocket.MessageBinary, audio)
}
