package main

import (
	"flag"
	"fmt"
	"io"
	"strconv"
	"strings"
	"time"
)

// newFlagSet creates a ContinueOnError FlagSet with output discarded; parse
// failures become validation errors instead of exiting the process.
func newFlagSet(name string) *flag.FlagSet {
	fs := flag.NewFlagSet(name, flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	return fs
}

// parseFlagSet parses args; returns remaining positional args.
func parseFlagSet(fs *flag.FlagSet, args []string) ([]string, error) {
	if err := fs.Parse(args); err != nil {
		return nil, err
	}
	return fs.Args(), nil
}

// flagParseOutcome converts a parse error to a validation Outcome.
func flagParseOutcome(command string, err error) Outcome {
	return errOutcome(validationErr(
		fmt.Sprintf("invalid flags for %s: %v", command, err),
		fmt.Sprintf("run 'superdoutor help %s' and pass only documented flags", strings.Fields(command)[0]),
		map[string]interface{}{"flag_error": err.Error(), "command": command},
	), guideNext())
}

// unexpectedArgsOutcome rejects leftover positional args (never silently ignore).
func unexpectedArgsOutcome(command string, rest []string) Outcome {
	return errOutcome(validationErr(
		fmt.Sprintf("unexpected arguments for %s: %s", command, strings.Join(rest, " ")),
		fmt.Sprintf("run 'superdoutor help %s' for the documented flags", strings.Fields(command)[0]),
		map[string]interface{}{"arguments": rest},
	), guideNext())
}

func checkNoArgs(command string, rest []string) *Outcome {
	if len(rest) > 0 {
		o := unexpectedArgsOutcome(command, rest)
		return &o
	}
	return nil
}

// splitCommand splits the leading subcommand from the remaining args.
func splitCommand(args []string) (string, []string) {
	if len(args) == 0 {
		return "", nil
	}
	return args[0], args[1:]
}

// hasHelpToken reports whether args contain a help token (-h/--help/-help,
// optionally =value), stopping at a "--" terminator.
func hasHelpToken(args []string) bool {
	for _, a := range args {
		if a == "--" {
			return false
		}
		if a == "-h" || a == "--help" || a == "-help" ||
			strings.HasPrefix(a, "--help=") || strings.HasPrefix(a, "-h=") || strings.HasPrefix(a, "-help=") {
			return true
		}
	}
	return false
}

// secondsDuration is a flag value accepting either plain seconds ("30",
// "0.5") or a Go duration ("30s", "500ms").
type secondsDuration struct{ d time.Duration }

func (s *secondsDuration) String() string {
	if s == nil {
		return "0s"
	}
	return s.d.String()
}

func (s *secondsDuration) Set(v string) error {
	v = strings.TrimSpace(v)
	if v == "" {
		return fmt.Errorf("empty duration")
	}
	last := v[len(v)-1]
	if (last >= 'a' && last <= 'z') || (last >= 'A' && last <= 'Z') {
		d, err := time.ParseDuration(v)
		if err != nil {
			return err
		}
		s.d = d
		return nil
	}
	f, err := strconv.ParseFloat(v, 64)
	if err != nil {
		return err
	}
	s.d = time.Duration(f * float64(time.Second))
	return nil
}
