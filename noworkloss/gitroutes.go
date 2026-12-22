// git is a legitimate thing for Bash to run, and most of it stays out of this hook's way.

package noworkloss

import (
	"os"
	"slices"
	"strings"

	"github.com/wow-look-at-my/slopfix/terminal"
)

// gitWrites reports what a git command writes, and whether it is one. Most
// verbs write nothing here.
func gitWrites(seg terminal.Segment, name string, rest []terminal.Word) ([]write, bool) {
	if name != "git" {
		return nil, false
	}
	dir := seg.Cwd
	relocated := seg.Relocated
	verb := ""
	var args []terminal.Word
	for i := 0; i < len(rest); i++ {
		t := rest[i].Text
		if !strings.HasPrefix(t, "-") {
			verb, args = t, rest[i+1:]
			break
		}
		if t == "-C" && i+1 < len(rest) {
			i++
			if !rest[i].Static {
				relocated = true
				continue
			}
			dir = terminal.Abs(dir, rest[i].Text)
			continue
		}
		if t == "--git-dir" || t == "--work-tree" || strings.HasPrefix(t, "--git-dir=") || strings.HasPrefix(t, "--work-tree=") {
			relocated = true
		}
		if terminal.GitOptionTakesValue(t) && i+1 < len(rest) {
			i++
		}
	}
	return gitVerbWrites(verb, args, dir, relocated), true
}

// gitVerbWrites applies the <write> entries of a verb. Getting this wrong in
// either direction costs. Denying `git checkout -b` breaks the branch every
// session is required to create, and allowing `git checkout master -- src/`
// hands over a whole directory of content with no tool call.
func gitVerbWrites(name string, args []terminal.Word, dir string, relocated bool) []write {
	verb := terminal.GitVerbNamed(name)
	flags, operands := verb.ScanArgs(args)
	dashDash := slices.ContainsFunc(args, func(a terminal.Word) bool { return a.Text == "--" })
	has := func(f string) bool { _, ok := flags[f]; return ok || f == "--" && dashDash }
	for _, w := range verb.Writes {
		if !w.Holds(has) || len(operands) < w.MinOperands {
			continue
		}
		// A bare ref switch replaces the tree with a commit git holds, which is
		// navigation rather than authoring.
		if w.Pathspec && !dashDash && len(operands) < 2 && !namesExistingPath(dir, operands) {
			continue
		}
		route := w.Route
		if route == "" {
			route = "git " + name
		}
		if relocated {
			return []write{{route: route, opaque: "a git command whose repository is relocated by an option or an environment variable, so where it writes is not in the command text"}}
		}
		return []write{{route: route, dir: dir, whole: true}}
	}
	return nil
}

// namesExistingPath separates `git checkout master` from `git checkout src/`
// by asking the filesystem rather than guessing from the spelling. A tag
// called a release tag looks exactly like a path.
func namesExistingPath(dir string, operands []terminal.Word) bool {
	for _, o := range operands {
		if !o.Static {
			return true // unknowable, and unknowable denies
		}
		p := terminal.Abs(dir, o.Text)
		if p == "" {
			return true
		}
		if _, err := os.Lstat(p); err == nil {
			return true
		}
	}
	return false
}
