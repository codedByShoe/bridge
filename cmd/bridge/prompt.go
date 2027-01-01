package main

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
)

type selectChoice struct {
	value string
	desc  string
}

func isTerminalFile(f *os.File) bool {
	if f == nil {
		return false
	}
	info, err := f.Stat()
	if err != nil {
		return false
	}
	return (info.Mode() & os.ModeCharDevice) != 0
}

func promptText(
	r *bufio.Reader,
	w io.Writer,
	label string,
	defaultVal string,
	validate func(string) error,
) (string, error) {
	for {
		if defaultVal != "" {
			_, _ = fmt.Fprintf(w, "? %s [%s]: ", label, defaultVal)
		} else {
			_, _ = fmt.Fprintf(w, "? %s: ", label)
		}

		line, err := r.ReadString('\n')
		if err != nil && !errors.Is(err, io.EOF) {
			return "", fmt.Errorf("read prompt input: %w", err)
		}

		val := strings.TrimSpace(line)
		if val == "" {
			val = defaultVal
		}

		if validate != nil {
			if valErr := validate(val); valErr != nil {
				_, _ = fmt.Fprintf(w, "  ! %v\n", valErr)
				if errors.Is(err, io.EOF) {
					return "", valErr
				}
				continue
			}
		}
		return val, nil
	}
}

func promptSelect(
	r *bufio.Reader,
	w io.Writer,
	label string,
	choices []selectChoice,
	defaultVal string,
) (string, error) {
	_, _ = fmt.Fprintf(w, "? %s:\n", label)
	defaultIdx := 1
	for i, c := range choices {
		suffix := ""
		if c.value == defaultVal {
			defaultIdx = i + 1
			suffix = " (default)"
		}
		_, _ = fmt.Fprintf(w, "  %d) %-10s — %s%s\n", i+1, c.value, c.desc, suffix)
	}

	for {
		_, _ = fmt.Fprintf(w, "  Select [%d/%s]: ", defaultIdx, defaultVal)
		line, err := r.ReadString('\n')
		if err != nil && !errors.Is(err, io.EOF) {
			return "", fmt.Errorf("read select input: %w", err)
		}

		raw := strings.ToLower(strings.TrimSpace(line))
		if raw == "" {
			return defaultVal, nil
		}

		if num, parseErr := strconv.Atoi(raw); parseErr == nil && num >= 1 && num <= len(choices) {
			return choices[num-1].value, nil
		}

		for _, c := range choices {
			if strings.ToLower(c.value) == raw {
				return c.value, nil
			}
		}

		_, _ = fmt.Fprintf(w, "  ! please enter a number 1-%d or option name\n", len(choices))
		if errors.Is(err, io.EOF) {
			return "", fmt.Errorf("invalid selection %q", raw)
		}
	}
}
