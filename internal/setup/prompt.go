package setup

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"strings"
)

type prompt struct {
	label, hint string
	value       string // the default
	optional    bool   // "-" clears it
	secret      bool   // read without echo; the default is never shown
	empty       string // how to describe an empty default
	check       func(string) error
}

// wizard asks questions on a line-based input. After the input ends, every
// remaining question takes its default.
type wizard struct {
	out    io.Writer
	in     *bufio.Reader
	secret func() (string, error)
	quiet  bool // accept every default without asking
	ended  bool
	err    error
}

func (w *wizard) say(text string) {
	if !w.quiet {
		fmt.Fprintln(w.out, text)
	}
}

func (w *wizard) section(name string) { w.say("\n" + name) }

func (w *wizard) ask(p prompt) string {
	if w.quiet || w.ended || w.err != nil {
		return p.value
	}
	for {
		fmt.Fprintf(w.out, "  %s%s [%s]: ", p.label, hint(p.hint), shown(p))
		var answer string
		var err error
		if p.secret && w.secret != nil {
			answer, err = w.secret()
			fmt.Fprintln(w.out)
		} else {
			answer, err = w.line()
		}
		if err != nil {
			if !errors.Is(err, io.EOF) {
				w.err = err
			}
			w.ended = true
			if answer == "" {
				fmt.Fprintln(w.out)
				return p.value
			}
		}
		answer = strings.TrimSpace(answer)
		switch {
		case answer == "":
			answer = p.value
		case answer == "-" && p.optional:
			answer = ""
		}
		if p.check == nil || (p.optional && answer == "") {
			return answer
		}
		problem := p.check(answer)
		if problem == nil {
			return answer
		}
		fmt.Fprintf(w.out, "    %s.\n", problem)
		if w.ended {
			w.err = fmt.Errorf("%s: %w", strings.ToLower(p.label), problem)
			return p.value
		}
	}
}

func (w *wizard) confirm(question string) bool {
	if w.quiet || w.ended || w.err != nil {
		return w.err == nil
	}
	for {
		fmt.Fprintf(w.out, "%s [Y/n]: ", question)
		answer, err := w.line()
		if err != nil && answer == "" {
			fmt.Fprintln(w.out)
			if !errors.Is(err, io.EOF) {
				w.err = err
			}
			return w.err == nil
		}
		switch strings.ToLower(strings.TrimSpace(answer)) {
		case "", "y", "yes":
			return true
		case "n", "no":
			return false
		}
	}
}

func (w *wizard) line() (string, error) {
	text, err := w.in.ReadString('\n')
	return strings.TrimRight(text, "\r\n"), err
}

func hint(text string) string {
	if text == "" {
		return ""
	}
	return " (" + text + ")"
}

func shown(p prompt) string {
	switch {
	case p.secret && p.value != "":
		return "set; Enter keeps it"
	case p.secret:
		return "not set"
	case p.value == "" && p.empty != "":
		return p.empty
	case p.value == "":
		return "none"
	default:
		return p.value
	}
}
