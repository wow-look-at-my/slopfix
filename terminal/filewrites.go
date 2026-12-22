// filewrites.go names the files a command writes, from its <write> entries.

package terminal

import (
	"path/filepath"
	"strings"

	"github.com/wow-look-at-my/go-containers/set"
)

// FileWrite is a file or a directory a command writes.
type FileWrite struct {
	Route string
	// Paths are the files. Dir is where a relative one resolves.
	Paths []Word
	Dir   string
	// Whole says the command writes somewhere under Dir and names no file.
	Whole bool
}

// ScanArgs splits the arguments into flags and operands. A value flag of p
// takes the next word. The letters of a short cluster each count too.
func (p *Program) ScanArgs(rest []Word) (map[string]Word, []Word) {
	return scanArgs(rest, p.ValueFlags)
}

// ScanFlagless is ScanArgs for a command whose flags take no next word.
func ScanFlagless(rest []Word) (map[string]Word, []Word) { return scanArgs(rest, nil) }

// ScanArgs is Program.ScanArgs for the arguments of a git verb.
func (v GitVerb) ScanArgs(rest []Word) (map[string]Word, []Word) {
	return scanArgs(rest, v.ValueFlags)
}

func scanArgs(rest []Word, takesValue []string) (map[string]Word, []Word) {
	valueFlags := set.Of(takesValue...)
	flags := map[string]Word{}
	var operands []Word
	dashDash := false
	for i := 0; i < len(rest); i++ {
		t := rest[i].Text
		switch {
		case dashDash:
			operands = append(operands, rest[i])
		case t == "--":
			dashDash = true
		case strings.HasPrefix(t, "--"):
			if k, v, ok := strings.Cut(t, "="); ok {
				flags[k] = Word{Text: v, Static: rest[i].Static}
				continue
			}
			if valueFlags.Contains(t) && i+1 < len(rest) {
				i++
				flags[t] = rest[i]
				continue
			}
			flags[t] = Word{Static: true}
		case len(t) > 1 && strings.HasPrefix(t, "-"):
			if valueFlags.Contains(t) && i+1 < len(rest) {
				i++
				flags[t] = rest[i]
				continue
			}
			flags[t] = Word{Text: t[1:], Static: rest[i].Static}
			for _, c := range t[1:] {
				short := "-" + string(c)
				if _, seen := flags[short]; !seen {
					flags[short] = Word{Static: true}
				}
			}
			// The last letter of a cluster can take a value: `tar -czf out.tgz`.
			if last := "-" + t[len(t)-1:]; len(t) > 2 && valueFlags.Contains(last) && i+1 < len(rest) {
				i++
				flags[last] = rest[i]
			}
		default:
			operands = append(operands, rest[i])
		}
	}
	return flags, operands
}

// FileWrites is every file the <write> entries of p say this command writes.
// name is the spelling the caller used, for the route.
func (p *Program) FileWrites(name string, rest []Word, cwd string) []FileWrite {
	flags, operands := p.ScanArgs(rest)
	has := func(f string) bool { _, ok := flags[f]; return ok }
	var out []FileWrite
	for _, w := range p.Writes {
		if !w.Holds(has) {
			continue
		}
		route := name
		args, ok := afterSubcommand(operands, w.Subcommand)
		if !ok {
			continue
		}
		if w.Subcommand != "" {
			route += " " + w.Subcommand
		}
		if w.Route != "" {
			route = w.Route
		}
		out = append(out, w.targets(route, flags, args, rest, cwd)...)
	}
	return out
}

// afterSubcommand is what follows the words of sub, when operands start with them.
func afterSubcommand(operands []Word, sub string) ([]Word, bool) {
	want := strings.Fields(sub)
	if len(operands) < len(want) {
		return nil, false
	}
	for i, w := range want {
		if operands[i].Text != w {
			return nil, false
		}
	}
	return operands[len(want):], true
}

func (w writeSpec) targets(route string, flags map[string]Word, operands, rest []Word, cwd string) []FileWrite {
	var out []FileWrite
	for _, f := range w.File {
		v, ok := flags[f]
		// A value that is not static is a file nobody can name, so it counts.
		if ok && !IsDevice(v.Text) && (v.Text != "" || !v.Static) {
			out = append(out, FileWrite{Route: route + " " + f, Paths: []Word{v}, Dir: cwd})
		}
	}
	if len(out) > 0 {
		return out
	}
	if len(w.Dir) > 0 {
		dir := cwd
		for _, f := range w.Dir {
			if v, ok := flags[f]; ok {
				dir = Abs(cwd, v.Text)
				break
			}
		}
		return []FileWrite{{Route: route, Dir: dir, Whole: true}}
	}
	if w.Assignment != "" {
		for _, a := range rest {
			if v, ok := strings.CutPrefix(a.Text, w.Assignment+"="); ok {
				return []FileWrite{{Route: route + " " + w.Assignment + "=", Paths: []Word{{Text: v, Static: a.Static}}, Dir: cwd}}
			}
		}
	}
	paths := w.operands(operands)
	if w.Operand == "prefix" {
		dir := cwd
		if len(operands) > 1 {
			dir = Abs(cwd, filepath.Dir(operands[len(operands)-1].Text))
		}
		return []FileWrite{{Route: route, Dir: dir, Whole: true}}
	}
	if len(paths) == 0 {
		return nil
	}
	return []FileWrite{{Route: route, Paths: paths, Dir: cwd}}
}

func (w writeSpec) operands(operands []Word) []Word {
	at := -1
	switch w.Operand {
	case "all":
		return operands
	case "first":
		at = 0
	case "second":
		at = 1
	case "last":
		// A lone operand is what the command reads.
		if at = len(operands) - 1; at == 0 || at > 0 && IsRemoteSpec(operands[at].Text) {
			return nil
		}
	}
	if at < 0 || at >= len(operands) {
		return nil
	}
	return operands[at : at+1]
}

// FormatsOnly reports a command that writes only a canonical reformat.
func (p *Program) FormatsOnly(rest []Word) bool {
	for _, sub := range p.Formats {
		if sub == "*" || len(rest) > 0 && rest[0].Text == sub {
			return true
		}
	}
	return false
}

// IsDevice reports a path that holds no content.
func IsDevice(p string) bool {
	return p == "/dev/null" || p == "/dev/stdout" || p == "/dev/stderr" ||
		p == "/dev/tty" || strings.HasPrefix(p, "/dev/fd/")
}

// IsRemoteSpec reports whether an operand names something on another host or
// in a container, rather than a local path.
func IsRemoteSpec(s string) bool {
	i := strings.IndexByte(s, ':')
	if i <= 1 {
		return false
	}
	return !strings.Contains(s[:i], "/")
}
