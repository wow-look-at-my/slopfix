// StripWrappers peels the layers between the words as written and the program that runs.

package terminal

import (
	"slices"
	"strings"

	"github.com/wow-look-at-my/go-containers/set"
)

// StripWrappers peels the layers between the words as written and the program
// that runs. So a single rule for sed covers a `sudo -E env` prefix, an
// `xargs` prefix and a `timeout` prefix alike. A list of the spellings of a
// program can never be complete. This resolves instead.
//
// A wrapper that takes its own VALUE flag has that flag's value dropped with
// it. Without that, a `nice` prefix leaves its priority where the program
// should be. The sed behind it is then never seen at all. A `timeout` prefix
// opens the same hole, with an operand instead of a flag value. The <wrapper>
// entries of programs.xml name each one.
func StripWrappers(argv []Word) []Word {
	for len(argv) > 0 {
		p, _ := ProgramNamed(CommandName(argv[0].Text))
		if p.Wrapper == nil {
			return argv
		}
		argv = p.Wrapper.strip(argv[1:])
	}
	return argv
}

// strip drops the wrapper's own words. It answers nil for a lookup, which
// runs nothing: `command -v X` only prints where X is.
func (w *wrapperSpec) strip(argv []Word) []Word {
	if w.Flags != nil && !*w.Flags {
		return argv
	}
	valueFlags := set.Of(w.ValueFlags...)
	for len(argv) > 0 {
		t := argv[0].Text
		switch {
		case valueFlags.Contains(t):
			argv = DropN(argv, 2)
			continue
		case strings.HasPrefix(t, "-"):
			// Short flags bundle, so `-pv` asks too.
			if w.LookupFlags != "" && !strings.HasPrefix(t, "--") && strings.ContainsAny(t[1:], w.LookupFlags) {
				return nil
			}
			argv = argv[1:]
			continue
		case w.Assignments && strings.Index(t, "=") > 0:
			argv = argv[1:]
			continue
		}
		break
	}
	argv = DropN(argv, w.Operands)
	if len(argv) > 0 && slices.Contains(w.Subcommands, argv[0].Text) {
		argv = argv[1:]
		for len(argv) > 0 && strings.HasPrefix(argv[0].Text, "-") {
			argv = argv[1:]
		}
	}
	return argv
}

// ResolveProgram names the program a command runs, and its own arguments.
// An empty name means nothing runs -- the words were all wrapper.
func ResolveProgram(argv []Word) (string, []Word) {
	eff := StripWrappers(argv)
	if len(eff) == 0 {
		return "", nil
	}
	return CommandName(eff[0].Text), eff[1:]
}

// DropN drops the leading n words, returning nil rather than a short slice.
func DropN(argv []Word, n int) []Word {
	if len(argv) <= n {
		return nil
	}
	return argv[n:]
}

