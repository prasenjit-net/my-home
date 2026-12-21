package voice

import (
	"context"
	"errors"
	"net/http"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"

	"github.com/prasenjit-net/my-home/internal/agent"
)

// The conversation protocol. The browser sends "start" when it hears speech,
// then 16 kHz PCM frames, then "end" after a pause, or "cancel" to drop the
// utterance or the answer in progress. The server sends:
//
//	ready       the conversation is open
//	transcript  the utterance so far, while the user speaks
//	heard       the final transcript, now sent to the agent
//	ignored     the utterance had no words; keep listening
//	reply       the agent's answer, followed by a binary WAV of it, unless
//	            an error says it could not be spoken
//	error       this turn failed; keep listening
//	closed      the conversation is over, with the reason
const (
	startMessage  = "start"
	endMessage    = "end"
	cancelMessage = "cancel"

	// Enough 100 ms frames for the longest utterance, with room for the
	// browser's pre-roll, so queuing a frame never blocks the reader.
	frameQueue     = maxUtteranceSeconds*10 + 64
	maxSpokenRunes = 600
)

type conversation struct {
	*Handler
	browser        *websocket.Conn
	owner, session string
}

type inbound struct {
	kind websocket.MessageType
	data []byte
	err  error
}

type transcription struct {
	text string
	err  error
}

// utterance streams one stretch of speech to Gemini while it is spoken.
type utterance struct {
	frames chan []byte
	bytes  int
	ended  bool
	result chan transcription
	cancel context.CancelFunc
}

type answer struct {
	text, warning string
	audio         []byte
	err           error
}

// response is an agent answer being prepared and synthesized.
type response struct {
	done   chan answer
	cancel context.CancelFunc
}

func (c *conversation) run(ctx context.Context) error {
	inbox := make(chan inbound)
	go func() {
		for {
			kind, data, err := c.browser.Read(ctx)
			select {
			case inbox <- inbound{kind, data, err}:
			case <-ctx.Done():
				return
			}
			if err != nil {
				return
			}
		}
	}()
	if err := c.send(ctx, "ready", ""); err != nil {
		return err
	}

	idle := time.NewTimer(idleTimeout)
	defer idle.Stop()
	var speech *utterance
	var pending *response
	stopSpeech := func() {
		if speech != nil {
			speech.cancel()
			speech = nil
		}
	}
	stopAnswer := func() {
		if pending != nil {
			pending.cancel()
			pending = nil
		}
	}
	defer stopSpeech()
	defer stopAnswer()

	for {
		var heard <-chan transcription
		if speech != nil {
			heard = speech.result
		}
		var answered <-chan answer
		if pending != nil {
			answered = pending.done
		}

		select {
		case <-ctx.Done():
			return ctx.Err()

		case <-idle.C:
			return c.send(ctx, "closed", "Stopped listening after 3 minutes without speech. Start the conversation again to keep talking.")

		case message := <-inbox:
			if message.err != nil {
				return message.err
			}
			if message.kind == websocket.MessageBinary {
				if speech == nil || speech.ended {
					continue // frames that were in flight when an utterance ended
				}
				if err := speech.add(message.data); err != nil {
					stopSpeech()
					if err := c.send(ctx, "error", err.Error()); err != nil {
						return err
					}
					idle.Reset(idleTimeout)
				}
				continue
			}
			switch string(message.data) {
			case startMessage:
				// Speaking over an answer interrupts it.
				stopAnswer()
				stopSpeech()
				speech = c.listen(ctx)
				idle.Stop()
			case endMessage:
				if speech != nil && !speech.ended {
					speech.ended = true
					close(speech.frames)
				}
			case cancelMessage:
				stopSpeech()
				stopAnswer()
				idle.Reset(idleTimeout)
			default:
				return errors.New("invalid voice control message")
			}

		case result := <-heard:
			speech.cancel()
			speech = nil
			switch {
			case errors.Is(result.err, errNoSpeech):
				if err := c.send(ctx, "ignored", ""); err != nil {
					return err
				}
				idle.Reset(idleTimeout)
			case errors.Is(result.err, errAudioLimit):
				if err := c.send(ctx, "error", "That was longer than 30 seconds. Try saying it in shorter parts."); err != nil {
					return err
				}
				idle.Reset(idleTimeout)
			case result.err != nil:
				c.logger.Warn("voice transcription failed", "error", result.err)
				if err := c.send(ctx, "error", "I couldn’t transcribe that. Try saying it again."); err != nil {
					return err
				}
				idle.Reset(idleTimeout)
			default:
				if err := c.send(ctx, "heard", result.text); err != nil {
					return err
				}
				pending = c.respond(ctx, result.text)
			}

		case result := <-answered:
			pending.cancel()
			pending = nil
			var turnErr *agent.TurnError
			if errors.As(result.err, &turnErr) && turnErr.Status == http.StatusNotFound {
				return c.send(ctx, "closed", turnErr.Message+" Start a new conversation.")
			}
			if result.err != nil {
				message := "The agent couldn’t answer. Try again."
				if turnErr != nil {
					message = turnErr.Message
				} else {
					c.logger.Warn("voice answer failed", "error", result.err)
				}
				if err := c.send(ctx, "error", message); err != nil {
					return err
				}
			} else {
				if err := c.send(ctx, "reply", result.text); err != nil {
					return err
				}
				if result.audio != nil {
					if err := c.browser.Write(ctx, websocket.MessageBinary, result.audio); err != nil {
						return err
					}
				} else if err := c.send(ctx, "error", result.warning); err != nil {
					return err
				}
			}
			idle.Reset(idleTimeout)
		}
	}
}

func (c *conversation) send(ctx context.Context, kind, text string) error {
	return wsjson.Write(ctx, c.browser, browserEvent{Type: kind, Text: text})
}

// listen opens a transcription for one utterance. Frames queue while Gemini
// connects, so the first words are not lost.
func (c *conversation) listen(ctx context.Context) *utterance {
	ctx, cancel := context.WithCancel(ctx)
	u := &utterance{frames: make(chan []byte, frameQueue), result: make(chan transcription, 1), cancel: cancel}
	go func() {
		text, err := c.transcribe(ctx, u.frames)
		u.result <- transcription{text, err}
	}()
	return u
}

func (u *utterance) add(frame []byte) error {
	if len(frame) == 0 || len(frame)%2 != 0 {
		return errors.New("The browser sent audio in the wrong format.")
	}
	u.bytes += len(frame)
	if u.bytes > maxPCMBytes {
		return errors.New("That was longer than 30 seconds. Try saying it in shorter parts.")
	}
	select {
	case u.frames <- frame:
		return nil
	default:
		return errors.New("The audio arrived faster than it could be transcribed. Try again.")
	}
}

func (c *conversation) transcribe(ctx context.Context, frames <-chan []byte) (string, error) {
	live, err := c.openTranscription(ctx)
	if err != nil {
		return "", err
	}
	defer live.CloseNow()
	if err := sendLiveInput(ctx, live, liveInput{ActivityStart: &struct{}{}}); err != nil {
		return "", err
	}

	// Gemini streams transcript updates while the user is still speaking.
	relayed := make(chan transcription, 1)
	go func() {
		text, err := relayTranscript(ctx, live, c.browser)
		relayed <- transcription{text, err}
	}()

	received := 0
	for sending := true; sending; {
		select {
		case frame, open := <-frames:
			if !open {
				sending = false
				break
			}
			received += len(frame)
			if err := sendLiveInput(ctx, live, liveInput{Audio: &liveAudio{MIMEType: pcmMIME, Data: frame}}); err != nil {
				return "", err
			}
		case result := <-relayed:
			// Gemini closed the stream before the utterance ended.
			if result.err == nil {
				result.err = errors.New("Gemini Live ended the transcription early")
			}
			return "", result.err
		case <-ctx.Done():
			return "", ctx.Err()
		}
	}
	if received == 0 {
		return "", errNoSpeech
	}
	if err := sendLiveInput(ctx, live, liveInput{ActivityEnd: &struct{}{}}); err != nil {
		return "", err
	}
	select {
	case result := <-relayed:
		return result.text, result.err
	case <-ctx.Done():
		return "", ctx.Err()
	}
}

// respond asks the agent for an answer and synthesizes it, in the background
// so that the user can interrupt.
func (c *conversation) respond(ctx context.Context, text string) *response {
	ctx, cancel := context.WithCancel(ctx)
	r := &response{done: make(chan answer, 1), cancel: cancel}
	go func() {
		reply, err := c.agent.Reply(ctx, c.owner, c.session, text)
		if err != nil {
			r.done <- answer{err: err}
			return
		}
		result := answer{text: reply.Text}
		spoken := speakable(reply.Text)
		if spoken == "" {
			result.warning = "The agent’s answer had nothing to read aloud."
		} else if result.audio, err = c.speak(ctx, spoken); err != nil {
			result.audio = nil
			result.warning = "I couldn’t read the answer aloud. It’s shown in the conversation."
			if ctx.Err() == nil {
				c.logger.Warn("voice synthesis failed", "error", err)
			}
		}
		r.done <- result
	}()
	return r
}

var (
	links      = regexp.MustCompile(`https?://\S+`)
	markup     = regexp.MustCompile("[*#`>|~]+")
	spaces     = regexp.MustCompile(`\s+`)
	sentenceAt = regexp.MustCompile(`[.!?]["”’)]?\s`)
)

// speakable turns a reply into text worth reading aloud: no markup or links,
// entity IDs as words, and at most a few sentences.
func speakable(text string) string {
	text = links.ReplaceAllString(text, "a link")
	text = markup.ReplaceAllString(text, "")
	text = strings.ReplaceAll(text, "_", " ")
	text = strings.TrimSpace(spaces.ReplaceAllString(text, " "))
	if utf8.RuneCountInString(text) <= maxSpokenRunes {
		return text
	}
	cut := string([]rune(text)[:maxSpokenRunes])
	if ends := sentenceAt.FindAllStringIndex(cut+" ", -1); len(ends) > 0 {
		cut = cut[:ends[len(ends)-1][1]]
	}
	return strings.TrimSpace(cut) + " The rest is in the Agent page."
}
