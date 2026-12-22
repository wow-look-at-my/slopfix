// git is a legitimate thing for Bash to run, and most of it stays out of this hook's way.

package noworkloss

import (
	"github.com/wow-look-at-my/go-containers/set"
	"os"
	"strings"
	"github.com/wow-look-at-my/slopfix/terminal"
)

// git is a legitimate thing for Bash to run, and most of it stays out of this
// hook's way.

// worktreeVerbs put content into the tree that no commit holds. `git stash
// pop` is absent: it puts back work this session stashed, which no edit tool
// can do.
var worktreeVerbs = map[string]string{
	"restore":  "git restore",
	"rebase":   "git rebase",
	"am":       "git am",
	"apply":    "git apply",
	"checkout": "git checkout",
	"reset":    "git reset",
}

// plumbingVerbs write objects, the index or refs directly. `git hash-object -w`
// followed by `git update-index --cacheinfo` produces a committed change that
// never existed as a file, which is the same act as editing a file.
// `git commit-tree` is absent: it wraps a tree the store already holds and moves no ref.
var plumbingVerbs = map[string]string{
	"hash-object":    "git hash-object -w",
	"update-index":   "git update-index",
	"update-ref":     "git update-ref",
	"fast-import":    "git fast-import",
	"mktree":         "git mktree",
	"read-tree":      "git read-tree",
	"checkout-index": "git checkout-index",
	"symbolic-ref":   "git symbolic-ref",
}

// gitValueOptions are the global options that take a separate value, so the verb
// is found rather than mistaken for an argument of theirs.
var gitValueOptions = set.Of[string]("-C", "-c", "--git-dir", "--work-tree",
	"--namespace", "--exec-path", "--config-env")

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
		if gitValueOptions.Contains(t) && i+1 < len(rest) {
			i++
		}
	}
	if verb == "" {
		return nil, true
	}

	route, hit := plumbingVerbs[verb]
	if !hit {
		route, hit = worktreeVerbs[verb]
	}
	if !hit || !gitVerbWrites(verb, args, dir) {
		return nil, true
	}
	if relocated {
		return []write{{route: route, opaque: "a git command whose repository is relocated by an option or an environment variable, so where it writes is not in the command text"}}, true
	}
	return []write{{route: route, dir: dir, whole: true}}, true
}

// gitVerbWrites narrows the verbs that only sometimes put content in the tree.
// Getting this wrong in either direction costs. Denying `git checkout -b` breaks
// the branch every session is required to create, and allowing `git checkout
// master -- src/` hands over a whole directory of content with no tool call.
func gitVerbWrites(verb string, args []terminal.Word, dir string) bool {
	flags, operands := scanArgs(args, set.Of[string]("-m", "--message", "-b", "-B", "-c", "-C", "--onto", "--strategy", "-s", "-X"))
	dashDash := false
	for _, a := range args {
		if a.Text == "--" {
			dashDash = true
		}
	}
	has := func(names ...string) bool {
		for _, n := range names {
			if _, ok := flags[n]; ok {
				return true
			}
		}
		return false
	}
	// --abort and --quit restore the starting state, and --continue/--skip carry
	// on an operation whose content decision was already made.
	if has("--abort", "--quit", "--continue", "--skip") {
		return false
	}

	switch verb {
	case "checkout":
		// A pathspec is the editing form. A bare ref switch replaces the tree
		// with a commit git holds, which is navigation rather than authoring.
		if has("-b", "-B", "--orphan", "--detach", "--track", "-t") {
			return false
		}
		return dashDash || len(operands) > 1 || namesExistingPath(dir, operands)
	case "restore":
		// --staged alone moves the index back to HEAD and leaves the file on disk.
		return !has("--staged") || has("--worktree", "-W")
	case "reset":
		// A soft or mixed reset moves refs and the index; only the flags below
		return has("--hard", "--merge", "--keep")
	case "symbolic-ref":
		// A ref name on its own prints where that ref points, which is a read.
		return len(operands) > 1 && !has("-d", "--delete")
	case "update-ref":
		// Setting a ref is the last step of the plumbing route, so it introduces
		return !has("-d", "--delete")
	}
	return true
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
