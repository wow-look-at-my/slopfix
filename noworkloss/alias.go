// An alias hides a destructive verb behind a harmless name, so aliases are read from git rather than guessed.

package noworkloss

import (
	"strings"

	"github.com/wow-look-at-my/go-containers/set"
	"github.com/wow-look-at-my/slopfix/terminal"
)

// An alias hides a destructive verb behind a harmless name, so aliases are read from git rather than guessed.
type aliasResolver struct {
	cache map[string]map[string]string
}

func newAliasResolver() *aliasResolver {
	return &aliasResolver{cache: map[string]map[string]string{}}
}

func (a *aliasResolver) table(dir string) map[string]string {
	// Aliases usually live in ~/.gitconfig, which is readable from anywhere,
	// so an unresolvable directory still gets a useful answer.
	if dir == terminal.UnknownDir {
		dir = "."
	}
	if t, ok := a.cache[dir]; ok {
		return t
	}
	t := map[string]string{}
	a.cache[dir] = t
	out, _, err := runGit(dir, "config", "--get-regexp", `^alias\.`)
	if err != nil {
		// git cannot read its own config, so it cannot resolve an alias either.
		return t
	}
	for _, line := range strings.Split(out, "\n") {
		name, value, ok := strings.Cut(strings.TrimSpace(line), " ")
		if !ok {
			continue
		}
		t[strings.TrimPrefix(name, "alias.")] = value
	}
	return t
}

// expand turns `git <alias> args` into the segments it runs. Returns nil when
// the verb is a builtin (git resolves those ahead of aliases and refuses to
// let an alias shadow a builtin) or when no such alias exists.
func (a *aliasResolver) expand(seg terminal.Segment, depth int) []terminal.Segment {
	if depth >= maxAliasDepth {
		return nil
	}
	g, ok := parseGit(seg.Argv, seg.Cwd, seg.Relocated)
	if !ok || g.verb == "" || gitBuiltins.Contains(g.verb) {
		return nil
	}
	value, found := a.table(g.dir)[g.verb]
	if !found || value == "" {
		return nil
	}
	rest := argsAfterVerb(seg.Argv, g.verb)

	// A `!` alias is a shell command, not a git subcommand. It gets parsed as
	// shell -- which is also what lets `!git reset --hard` be seen at all.
	if shell, isShell := strings.CutPrefix(value, "!"); isShell {
		text := shell
		if len(rest) > 0 {
			text += " " + shellJoin(rest)
		}
		segs, _, parsed := terminal.ParseSegments(text, g.dir)
		if !parsed {
			return nil
		}
		return segs
	}

	argv := []terminal.Word{{Text: "git", Static: true}}
	for _, fld := range strings.Fields(value) {
		argv = append(argv, terminal.Word{Text: fld, Static: true})
	}
	argv = append(argv, rest...)
	return []terminal.Segment{{Argv: argv, Cwd: g.dir, Relocated: seg.Relocated}}
}

const maxAliasDepth = 3

// argsAfterVerb returns the words following the subcommand.
func argsAfterVerb(argv []terminal.Word, verb string) []terminal.Word {
	for i, a := range argv {
		if a.Text == verb {
			return argv[i+1:]
		}
	}
	return nil
}

// Verbs git resolves itself. Listed only to skip a config read on the common
// path -- a name missing from here costs a `git config` call, never a wrong
// verdict.
var gitBuiltins = set.Of[string]("add", "am", "annotate", "apply", "archive",
	"bisect", "blame", "branch", "bundle", "cat-file",
	"check-ignore", "checkout", "checkout-index", "cherry",
	"cherry-pick", "clean", "clone", "commit", "config",
	"count-objects", "describe", "diff", "diff-tree",
	"difftool", "fetch", "filter-branch", "for-each-ref",
	"format-patch", "fsck", "gc", "grep", "help",
	"init", "log", "ls-files", "ls-remote", "ls-tree",
	"merge", "merge-base", "mergetool", "mv", "notes",
	"pull", "push", "range-diff", "rebase", "reflog",
	"remote", "repack", "replace", "reset", "restore",
	"rev-list", "rev-parse", "revert", "rm", "shortlog",
	"show", "show-ref", "sparse-checkout", "stash",
	"status", "submodule", "switch", "symbolic-ref",
	"tag", "update-index", "update-ref", "var",
	"verify-commit", "version", "whatchanged", "worktree")
