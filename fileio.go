package main

import (
	"io"
	"os"
	"strings"
)

// stdin is the reader used for --*-file '-' input. It defaults to os.Stdin;
// tests may replace it with a strings.Reader. When it still points at the
// original os.Stdin, the current os.Stdin is used (so a replaced os.Stdin
// pipe is honoured).
var stdin io.Reader = os.Stdin

var origStdin = stdin

// effectiveStdin returns the stdin reader to use for this invocation.
func effectiveStdin() io.Reader {
	if stdin != nil && stdin != origStdin {
		return stdin
	}
	return os.Stdin
}

// normalizePromptText trims trailing blank lines / trailing newline so a
// prompt read from a file or stdin carries no trailing whitespace noise.
// Internal content (including interior blank lines) is preserved.
func normalizePromptText(s string) string {
	s = strings.ReplaceAll(s, "\r\n", "\n")
	s = strings.TrimSuffix(s, "\n")
	lines := strings.Split(s, "\n")
	for len(lines) > 0 && strings.TrimSpace(lines[len(lines)-1]) == "" {
		lines = lines[:len(lines)-1]
	}
	return strings.Join(lines, "\n")
}

// readPromptFrom reads all of r and normalizes it as prompt text.
func readPromptFrom(r io.Reader) (string, error) {
	b, err := io.ReadAll(r)
	if err != nil {
		return "", err
	}
	return normalizePromptText(string(b)), nil
}

// readPromptFile reads a prompt from a file path, or stdin when path is "-".
func readPromptFile(path string) (string, error) {
	return readPromptFileFrom(path, effectiveStdin())
}

func readPromptFileFrom(path string, stdinReader io.Reader) (string, error) {
	if path == "-" {
		return readPromptFrom(stdinReader)
	}
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	return readPromptFrom(f)
}

// isTerminal reports whether f is an interactive character device (TTY).
func isTerminal(f *os.File) bool {
	if f == nil {
		return false
	}
	info, err := f.Stat()
	if err != nil {
		return false
	}
	return info.Mode()&os.ModeCharDevice != 0
}

// isTTYWriter reports whether w is a terminal *os.File (false for pipes/buffers).
func isTTYWriter(w io.Writer) bool {
	f, ok := w.(*os.File)
	if !ok {
		return false
	}
	return isTerminal(f)
}

// isTTYReader reports whether r is a terminal.
func isTTYReader(r io.Reader) bool {
	f, ok := r.(*os.File)
	if !ok {
		return false
	}
	return isTerminal(f)
}
