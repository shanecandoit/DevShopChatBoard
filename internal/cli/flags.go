package cli

import (
	"errors"
	"flag"
	"fmt"
	"strings"
)

// newFlags makes the flag set for one command. Problems and -h output go to stderr.
func newFlags(env Env, name, synopsis string) *flag.FlagSet {
	fs := flag.NewFlagSet(name, flag.ContinueOnError)
	fs.SetOutput(env.Stderr)
	fs.Usage = func() {
		fmt.Fprintf(env.Stderr, "usage: devshop %s\n", synopsis)
		hasFlags := false
		fs.VisitAll(func(*flag.Flag) { hasFlags = true })
		if hasFlags {
			fmt.Fprintln(env.Stderr, "\nflags:")
			fs.PrintDefaults()
		}
	}
	return fs
}

// reportedError is a flag error the flag package has already printed.
type reportedError struct{ err error }

func (e reportedError) Error() string { return e.err.Error() }
func (e reportedError) Unwrap() error { return e.err }

// parse parses flags that may come before, between or after the positional
// arguments, so both "card move DS-1 review --force" and
// "card move --force DS-1 review" work. It returns the positional arguments.
// Everything after "--" is positional.
func parse(fs *flag.FlagSet, args []string) ([]string, error) {
	var pos []string
	for {
		if err := fs.Parse(args); err != nil {
			if errors.Is(err, flag.ErrHelp) {
				return nil, err
			}
			return nil, reportedError{err}
		}
		rest := fs.Args()
		consumed := args[:len(args)-len(rest)]
		if len(consumed) > 0 && consumed[len(consumed)-1] == "--" {
			return append(pos, rest...), nil
		}
		if len(rest) == 0 {
			return pos, nil
		}
		pos = append(pos, rest[0])
		args = rest[1:]
	}
}

// wantArgs checks the number of positional arguments.
func wantArgs(pos []string, n int, synopsis string) error {
	if len(pos) != n {
		return usagef("usage: devshop %s", synopsis)
	}
	return nil
}

// csvFlag collects values given as a comma-separated list, a repeated flag, or both.
type csvFlag []string

func (f *csvFlag) String() string { return strings.Join(*f, ",") }

func (f *csvFlag) Set(v string) error {
	for _, part := range strings.Split(v, ",") {
		if part = strings.TrimSpace(part); part != "" {
			*f = append(*f, part)
		}
	}
	return nil
}

// multiFlag collects one value per use of the flag. Commas are kept, for
// free text such as acceptance criteria.
type multiFlag []string

func (f *multiFlag) String() string { return strings.Join(*f, "; ") }

func (f *multiFlag) Set(v string) error {
	if v = strings.TrimSpace(v); v != "" {
		*f = append(*f, v)
	}
	return nil
}
