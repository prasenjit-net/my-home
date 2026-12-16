package voice

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
)

const (
	liveEndpoint = "wss://generativelanguage.googleapis.com/ws/google.ai.generativelanguage.v1beta.GenerativeService.BidiGenerateContent"
	ttsEndpoint  = "https://generativelanguage.googleapis.com/v1beta/interactions"
	pcmMIME      = "audio/pcm;rate=16000"
	maxPCMBytes  = maxRecordingSeconds * 16000 * 2
)

var (
	errNoSpeech   = errors.New("no speech detected")
	errAudioLimit = errors.New("audio duration limit exceeded")
)

type liveInput struct {
	Audio         *liveAudio `json:"audio,omitempty"`
	ActivityStart *struct{}  `json:"activityStart,omitempty"`
	ActivityEnd   *struct{}  `json:"activityEnd,omitempty"`
}

type liveAudio struct {
	MIMEType string `json:"mimeType"`
	Data     []byte `json:"data"`
}

type liveMessage struct {
	SetupComplete *struct{} `json:"setupComplete"`
	ServerContent *struct {
		InputTranscription *struct {
			Text string `json:"text"`
		} `json:"inputTranscription"`
		InterimInputTranscription *struct {
			Text string `json:"text"`
		} `json:"interimInputTranscription"`
		TurnComplete       bool `json:"turnComplete"`
		GenerationComplete bool `json:"generationComplete"`
	} `json:"serverContent"`
}

func (h *Handler) openTranscription(ctx context.Context) (*websocket.Conn, error) {
	ctx, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()

	header := make(http.Header)
	header.Set("x-goog-api-key", h.apiKey)
	live, _, err := websocket.Dial(ctx, h.liveURL, &websocket.DialOptions{HTTPClient: h.client, HTTPHeader: header})
	if err != nil {
		return nil, fmt.Errorf("connect to Gemini Live: %w", err)
	}
	live.SetReadLimit(1 << 20)

	setup := json.RawMessage(`{"setup":{
		"model":"models/gemini-transcribe-live-1",
		"generationConfig":{"responseModalities":["TEXT"]},
		"inputAudioTranscription":{"mode":"VERBATIM"},
		"realtimeInputConfig":{"automaticActivityDetection":{"disabled":true}}
	}}`)
	if err := wsjson.Write(ctx, live, setup); err != nil {
		live.CloseNow()
		return nil, fmt.Errorf("configure Gemini Live: %w", err)
	}
	var initial liveMessage
	if err := wsjson.Read(ctx, live, &initial); err != nil {
		live.CloseNow()
		return nil, fmt.Errorf("read Gemini Live setup: %w", err)
	}
	if initial.SetupComplete == nil {
		live.CloseNow()
		return nil, errors.New("Gemini Live did not acknowledge setup")
	}
	return live, nil
}

func sendLiveInput(ctx context.Context, live *websocket.Conn, input liveInput) error {
	if err := wsjson.Write(ctx, live, struct {
		Input liveInput `json:"realtimeInput"`
	}{input}); err != nil {
		return fmt.Errorf("send audio or turn marker to Gemini Live: %w", err)
	}
	return nil
}

func streamAudio(ctx context.Context, browser, live *websocket.Conn) error {
	var received int
	for {
		kind, frame, err := browser.Read(ctx)
		if err != nil {
			return err
		}
		if kind == websocket.MessageText {
			if string(frame) != "stop" {
				return errors.New("invalid voice control message")
			}
			if received == 0 {
				return errNoSpeech
			}
			return sendLiveInput(ctx, live, liveInput{ActivityEnd: &struct{}{}})
		}
		if len(frame) == 0 || len(frame)%2 != 0 {
			return errors.New("invalid 16-bit PCM frame")
		}
		received += len(frame)
		if received > maxPCMBytes {
			return errAudioLimit
		}
		if err := sendLiveInput(ctx, live, liveInput{Audio: &liveAudio{MIMEType: pcmMIME, Data: frame}}); err != nil {
			return err
		}
	}
}

func relayTranscript(ctx context.Context, live, browser *websocket.Conn) (string, error) {
	var finalized string
	var finish context.CancelFunc
	readCtx := ctx
	for {
		var message liveMessage
		if err := wsjson.Read(readCtx, live, &message); err != nil {
			if finish != nil && (errors.Is(err, context.DeadlineExceeded) || websocket.CloseStatus(err) == websocket.StatusNormalClosure) {
				break
			}
			return "", fmt.Errorf("read Gemini Live transcript: %w", err)
		}
		content := message.ServerContent
		if content == nil {
			continue
		}

		if content.InputTranscription != nil {
			finalized = joinTranscript(finalized, content.InputTranscription.Text)
			if err := wsjson.Write(ctx, browser, browserEvent{Type: "transcript", Text: finalized}); err != nil {
				return "", err
			}
		} else if content.InterimInputTranscription != nil {
			preview := joinTranscript(finalized, content.InterimInputTranscription.Text)
			if err := wsjson.Write(ctx, browser, browserEvent{Type: "transcript", Text: preview}); err != nil {
				return "", err
			}
		}

		if finish == nil && (content.TurnComplete || content.GenerationComplete) {
			// Gemini can deliver the final input transcription after the completion event.
			readCtx, finish = context.WithTimeout(ctx, 350*time.Millisecond)
			defer finish()
		}
	}
	if finalized == "" {
		return "", errNoSpeech
	}
	return finalized, wsjson.Write(ctx, browser, browserEvent{Type: "transcript", Text: finalized})
}

func joinTranscript(prefix, segment string) string {
	segment = strings.TrimSpace(segment)
	if prefix == "" || segment == "" {
		return prefix + segment
	}
	return prefix + " " + segment
}

func (h *Handler) speak(ctx context.Context, reply string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()

	// Pass the finalized transcript as verbatim text for synthesis.
	payload, err := json.Marshal(map[string]any{
		"model": "gemini-3.8-flash-lite-tts",
		"store": false,
		"input": []any{map[string]any{
			"type":    "user_input",
			"content": []map[string]string{{"type": "text", "text": reply}},
		}},
		"response_format": map[string]string{"type": "audio", "mime_type": "audio/wav"},
		"generation_config": map[string]any{
			"speech_config": []map[string]string{{"voice": "Kore"}},
		},
	})
	if err != nil {
		return nil, err
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, h.ttsURL, bytes.NewReader(payload))
	if err != nil {
		return nil, err
	}
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("x-goog-api-key", h.apiKey)

	response, err := h.client.Do(request)
	if err != nil {
		return nil, fmt.Errorf("call Gemini TTS: %w", err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("Gemini TTS returned HTTP %d", response.StatusCode)
	}

	var result struct {
		Steps []struct {
			Type    string `json:"type"`
			Content []struct {
				Type string `json:"type"`
				Data []byte `json:"data"`
			} `json:"content"`
		} `json:"steps"`
	}
	if err := json.NewDecoder(io.LimitReader(response.Body, 4<<20)).Decode(&result); err != nil {
		return nil, fmt.Errorf("decode Gemini TTS response: %w", err)
	}
	for _, step := range result.Steps {
		if step.Type != "model_output" {
			continue
		}
		for _, content := range step.Content {
			if content.Type == "audio" && len(content.Data) > 12 &&
				string(content.Data[:4]) == "RIFF" && string(content.Data[8:12]) == "WAVE" {
				return content.Data, nil
			}
		}
	}
	return nil, errors.New("Gemini TTS did not return WAV audio")
}
