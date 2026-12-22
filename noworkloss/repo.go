// A hung git costs the session directly, and past this budget unknown denies.

package noworkloss

import (
	"context"
	"errors"
	"github.com/wow-look-at-my/slopfix/terminal"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

// A hung git costs the session directly, and past this budget unknown denies.
const gitTimeout = 3 * time.Second

// A push reaches the network, so it gets more room, but stays bounded.
const preservePushTimeout = 8 * time.Second

var (
	errUnknownDir  = errors.New("target directory is not statically known")
	errNoRemoteRef = errors.New("no remote-tracking ref locally, so what the remote holds is unknown -- git fetch first")
)

type repoState struct {
	root      string
	inRepo    bool
	tracked   []string
	untracked []string
	ignored   []string
	stash     int
	err       error

	ignoredLoaded bool
	stashLoaded   bool
}

// repoCache keeps a single probe per directory per hook invocation, so a chain never pays for status again.
type repoCache struct{ m map[string]*repoState }

func newRepoCache() *repoCache { return &repoCache{m: map[string]*repoState{}} }

func (c *repoCache) probe(dir string) *repoState {
	if dir == terminal.UnknownDir {
		return &repoState{err: errUnknownDir}
	}
	if st, ok := c.m[dir]; ok {
		return st
	}
	st := probeDir(dir)
	c.m[dir] = st
	return st
}

func probeDir(dir string) *repoState {
	st := &repoState{}
	root, stderr, err := runGit(dir, "rev-parse", "--show-toplevel")
	if err != nil {
		// "not a repository" is a real answer: there is no uncommitted work
		// here to lose. Anything else is a failure to determine state.
		if strings.Contains(strings.ToLower(stderr), "not a git repository") {
			return st
		}
		st.err = err
		return st
	}
	st.root = strings.TrimSpace(root)
	st.inRepo = st.root != ""
	if !st.inRepo {
		return st
	}

	// -uall matters: the default collapses an untracked directory to its name,
	out, _, err := runGit(st.root, "status", "--porcelain=v2", "-z", "--untracked-files=all")
	if err != nil {
		st.err = err
		return st
	}
	st.tracked, st.untracked, _ = parseStatusZ(out)
	return st
}

// ensureIgnored is separate because --ignored makes git walk every ignored
// path, which is the expensive case. Only `clean -x` needs it.
func (c *repoCache) ensureIgnored(st *repoState) {
	if st.ignoredLoaded || !st.inRepo || st.err != nil {
		return
	}
	st.ignoredLoaded = true
	out, _, err := runGit(st.root, "status", "--porcelain=v2", "-z", "--ignored=matching")
	if err != nil {
		st.err = err
		return
	}
	_, _, st.ignored = parseStatusZ(out)
}

func (c *repoCache) ensureStash(st *repoState) {
	if st.stashLoaded || !st.inRepo || st.err != nil {
		return
	}
	st.stashLoaded = true
	out, _, err := runGit(st.root, "stash", "list")
	if err != nil {
		st.err = err
		return
	}
	for _, line := range strings.Split(strings.TrimSpace(out), "\n") {
		if strings.TrimSpace(line) != "" {
			st.stash++
		}
	}
}

// parseStatusZ splits `status --porcelain=v2 -z`. NUL-separated records mean
// paths arrive raw, so a path with a space stays whole. A rename record is
// followed by a field that holds the path. The parser consumes it, so it
// never reads that path as a record.
func parseStatusZ(out string) (tracked, untracked, ignored []string) {
	fields := strings.Split(out, "\x00")
	for i := 0; i < len(fields); i++ {
		rec := fields[i]
		if len(rec) < 3 {
			continue
		}
		// The record type sets the count of space-separated fields before the path.
		before := map[byte]int{'1': 8, '2': 9, 'u': 10, '?': 1, '!': 1}[rec[0]]
		if before == 0 {
			continue
		}
		parts := strings.SplitN(rec, " ", before+1)
		if len(parts) != before+1 {
			continue
		}
		path := parts[before]
		switch rec[0] {
		case '?':
			untracked = append(untracked, path)
		case '!':
			ignored = append(ignored, path)
		case '2':
			i++
			fallthrough
		default:
			if rec[0] != 'u' && submoduleCommitOnly(parts[2]) {
				continue
			}
			tracked = append(tracked, path)
		}
	}
	return tracked, untracked, ignored
}

// submoduleCommitOnly reads the v2 submodule field "S<c><m><u>".
func submoduleCommitOnly(field string) bool {
	return len(field) == 4 && field[0] == 'S' && field[2] == '.' && field[3] == '.'
}

func runGit(dir string, args ...string) (stdout, stderr string, err error) {
	return runGitEnvTimeout(dir, gitTimeout, nil, args...)
}

// runGitEnvTimeout is runGit with the extras a preservation commit needs and
// an ordinary status probe never does. A bounded set of extra environment
// variables (GIT_INDEX_FILE, to build a commit through a throwaway index
// instead of the user's own), and a timeout of the caller's choosing (a push
// reaches the network, so it gets more than the status budget).
func runGitEnvTimeout(dir string, timeout time.Duration, extraEnv []string, args ...string) (stdout, stderr string, err error) {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	// A repository hook can refuse or hang, and must not decide what preservation does.
	full := append([]string{"-C", dir, "-c", "core.hooksPath=" + os.DevNull}, args...)
	cmd := exec.CommandContext(ctx, "git", full...)
	var out, errb strings.Builder
	cmd.Stdout = &out
	cmd.Stderr = &errb
	// Never let a hook prompt for credentials or open an editor.
	env := append(cmd.Environ(), "GIT_TERMINAL_PROMPT=0", "GIT_OPTIONAL_LOCKS=0", "GIT_PAGER=cat")
	cmd.Env = append(env, extraEnv...)
	err = cmd.Run()
	if ctx.Err() != nil {
		err = ctx.Err()
	}
	return out.String(), errb.String(), err
}

// atRisk returns the entries of each requested class that the finding's paths
// cover. A nil path list means the command operates on the whole repository.
func (st *repoState) atRisk(f *finding, cwd string) (tracked, untracked, ignored []string) {
	sel := func(entries []string) []string {
		if f.paths == nil {
			return entries
		}
		var hit []string
		for _, e := range entries {
			for _, p := range f.paths {
				if coversPath(st.root, cwd, p, e) {
					hit = append(hit, e)
					break
				}
			}
		}
		return hit
	}
	if f.haz&hazTracked != 0 {
		tracked = sel(st.tracked)
	}
	if f.haz&hazUntracked != 0 {
		untracked = sel(st.untracked)
	}
	if f.haz&hazIgnored != 0 {
		ignored = sel(st.ignored)
	}
	return tracked, untracked, ignored
}

// coversPath reports whether a command operand names a status entry, either
// directly or by containing it.
func coversPath(root, cwd string, operand terminal.Word, entry string) bool {
	if !operand.Static {
		// An operand that is not static names no path this can compare.
		return false
	}
	abs := operand.Text
	if !filepath.IsAbs(abs) {
		if cwd == terminal.UnknownDir {
			return false
		}
		abs = filepath.Join(cwd, abs)
	}
	rel, err := filepath.Rel(root, filepath.Clean(abs))
	if err != nil || strings.HasPrefix(rel, "..") {
		// git names root by its physical path, and a cwd under a symlink such as macOS /var spells it another way.
		rel, err = filepath.Rel(root, physicalPath(filepath.Clean(abs)))
	}
	if err != nil || strings.HasPrefix(rel, "..") {
		return false // outside this repository
	}
	entry = strings.TrimSuffix(entry, "/")
	if rel == "." {
		return true
	}
	// Containment counts in both directions, since git can report a collapsed
	// directory as the entry.
	return rel == entry ||
		strings.HasPrefix(entry, rel+"/") ||
		strings.HasPrefix(rel, entry+"/")
}
