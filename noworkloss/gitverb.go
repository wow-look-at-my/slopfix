// What class of content a command can destroy: `reset --hard` and `clean -fd` spare opposite halves.

package noworkloss

import (
	"github.com/wow-look-at-my/go-containers/set"
	"github.com/wow-look-at-my/slopfix/terminal"
	"path/filepath"
	"strings"
)

// What class of content a command can destroy: `reset --hard` and `clean -fd` spare opposite halves.
type hazard uint8

// There is deliberately no class for refs and commits: a command destroying
// those is refused outright, since no local state can make it safe.
const (
	hazTracked hazard = 1 << iota
	hazUntracked
	hazIgnored
	hazStash
)

// A reason to look at repository state, or -- when always is set -- to refuse
// without looking.
type finding struct {
	label   string // the command, normalized for the message
	haz     hazard
	dir     string
	paths   []terminal.Word // path-scoped check; nil means the whole repository
	always  bool
	reason  string // complete message, always-deny only
	rewrite string
	// reach asks whether the commits survive elsewhere, rather than refusing outright.
	reach *reachCheck
	// fromScript marks a finding read out of a script FILE. classifySegment
	fromScript bool
}

type gitCall struct {
	verb     string
	sub      string // leading operand, for verbs that dispatch on it
	flags    map[string]bool
	operands []terminal.Word
	dashDash bool
	dir      string
	static   bool
	argv     []terminal.Word
}

func (g *gitCall) has(names ...string) bool {
	for _, n := range names {
		if g.flags[n] {
			return true
		}
	}
	return false
}

// parseGit walks git's global options to find the verb, applying -C and
// --work-tree to the directory as it goes. Reports false when the text runs
// out mid-option, which the caller treats as unparseable.
func parseGit(argv []terminal.Word, cwd string, gitEnv bool) (*gitCall, bool) {
	g := &gitCall{flags: map[string]bool{}, dir: cwd, static: true}
	if gitEnv {
		g.dir = terminal.UnknownDir
	}
	i := 1
	for ; i < len(argv); i++ {
		t := argv[i].Text
		switch {
		case t == "-C", t == "--work-tree":
			if i+1 >= len(argv) {
				return nil, false
			}
			g.dir = joinDir(g.dir, argv[i+1])
			i++
		case strings.HasPrefix(t, "--work-tree="):
			g.dir = joinDir(g.dir, terminal.Word{Text: strings.TrimPrefix(t, "--work-tree="), Static: argv[i].Static})
		case terminal.GitOptionTakesValue(t):
			if i+1 >= len(argv) {
				return nil, false
			}
			if t == "--git-dir" {
				g.dir = terminal.UnknownDir
			}
			i++
		case strings.HasPrefix(t, "--git-dir="):
			g.dir = terminal.UnknownDir
		case strings.HasPrefix(t, "-"):
			// Any other global option is a flag with no separate value.
		default:
			g.verb = t
			g.argv = argv
			g.flags, g.operands, g.dashDash, g.static = splitArgs(argv[i+1:])
			if len(g.operands) > 0 {
				g.sub = g.operands[0].Text
			}
			return g, true
		}
	}
	return nil, false // `git` with no verb destroys nothing, but says nothing either
}

// splitArgs separates flags from operands.
func splitArgs(rest []terminal.Word) (flags map[string]bool, operands []terminal.Word, dashDash, static bool) {
	flags = map[string]bool{}
	static = true
	for _, a := range rest {
		if !a.Static {
			static = false
		}
		t := a.Text
		switch {
		case dashDash:
			operands = append(operands, a)
		case t == "--":
			dashDash = true
		case strings.HasPrefix(t, "--"):
			name := t
			if i := strings.Index(t, "="); i > 0 {
				name = t[:i]
			}
			flags[name] = true
		case len(t) > 1 && strings.HasPrefix(t, "-"):
			flags[t] = true
			for _, c := range t[1:] {
				flags["-"+string(c)] = true
			}
		default:
			operands = append(operands, a)
		}
	}
	return flags, operands, dashDash, static
}

func joinDir(cwd string, w terminal.Word) string {
	if !w.Static || w.Text == "" {
		return terminal.UnknownDir
	}
	if filepath.IsAbs(w.Text) {
		return filepath.Clean(w.Text)
	}
	if cwd == terminal.UnknownDir {
		return terminal.UnknownDir
	}
	return filepath.Clean(filepath.Join(cwd, w.Text))
}

// losses are the kinds of content the loses= of programs.xml names.
var losses = map[string]hazard{
	"tracked": hazTracked, "untracked": hazUntracked, "ignored": hazIgnored, "stash": hazStash,
}

// reaches are the commit checks the reach= of programs.xml names.
var reaches = map[string]reachKind{"orphans": reachOrphans, "pushed": reachPushed}

// tableFinding answers from the <destroys> entries of the verb.
func tableFinding(g *gitCall, orig string) *finding {
	has := func(f string) bool { return g.flags[f] || f == "--" && g.dashDash }
	for _, d := range terminal.GitVerbNamed(g.verb).Destroys {
		if d.Sub != "" && d.Sub != g.sub || !d.Holds(has) {
			continue
		}
		label := d.Label
		if label == "" {
			label = strings.TrimSpace("git " + g.verb + " " + d.Sub)
		}
		f := &finding{
			label: label, dir: g.dir,
			rewrite: strings.NewReplacer("{cmd}", orig, "{verb}", g.verb).Replace(d.Instead),
		}
		for _, l := range d.Loses {
			f.haz |= losses[l]
		}
		if kind, ok := reaches[d.Reach]; ok {
			f.reach = &reachCheck{kind: kind}
		}
		return f
	}
	return nil
}

// classifyGit returns what this git invocation puts at risk, or nil. A verb
// here is one whose answer needs its refspec, its branch or its paths.
func classifyGit(seg terminal.Segment) *finding {
	g, ok := parseGit(seg.Argv, seg.Cwd, seg.Relocated)
	if !ok {
		return nil
	}
	orig := shellJoin(seg.Argv)
	if f := tableFinding(g, orig); f != nil {
		return f
	}

	switch g.verb {
	case "push":
		if g.has("--force-with-lease", "--force-if-includes") {
			return nil
		}
		if g.has("--mirror") {
			// --mirror rewrites every ref together, so there is no bounded set
			// of commits to check for survival.
			return &finding{
				label: "git push --mirror", always: true, dir: g.dir,
				reason:  "blocked: --mirror overwrites every remote ref at once, so what it would discard cannot be enumerated.",
				rewrite: "git push --force-with-lease <remote> <branch>   # one ref at a time",
			}
		}
		forced := g.has("-f", "--force")
		for _, o := range g.operands {
			if strings.HasPrefix(o.Text, "+") && strings.Contains(o.Text, ":") {
				forced = true
			}
		}
		deleting := g.has("--delete", "-d")
		for _, o := range g.operands {
			// A refspec with nothing before the colon pushes nothing to dst,
			// which deletes it.
			if strings.HasPrefix(strings.TrimPrefix(o.Text, "+"), ":") {
				deleting = true
			}
		}
		if deleting {
			// A remote branch is never deleted from here, whether its commits survive
			// elsewhere. The branch is what a pull request, a CI run and a consumer
			// following it by name are attached to. Deleting it ends all of those. The
			// bot that merges a pull request deletes its head branch afterwards.
			return &finding{
				label: "git push --delete", always: true, dir: g.dir,
				reason:  "blocked: deleting a remote branch ends the pull request, the CI run and every consumer attached to it by name; a merged branch is deleted by the merge, and an unwanted one is left alone.",
				rewrite: "git push origin <branch>   # keep pushing to it; the merge deletes it",
			}
		}
		if !forced {
			return nil
		}
		remote, dst, src := parsePushSpec(g.operands)
		if isProtectedRef(dst) {
			return protectedRefFinding(g.dir, "git push "+dst)
		}
		return &finding{
			label: "git push --force", dir: g.dir,
			rewrite: shellJoin(replaceFlag(seg.Argv, []string{"-f", "--force"}, "--force-with-lease")) +
				"   # refuses if the remote moved since you last fetched",
			reach: &reachCheck{kind: reachRef, remote: remote, dst: dst, src: src},
		}

	case "branch":
		if g.has("-D") || (g.has("-d", "--delete") && g.has("-f", "--force")) {
			name := lastOperand(g.operands)
			if name == "" {
				return nil
			}
			ref := "refs/heads/" + name
			return &finding{
				label: "git branch -D " + name, dir: g.dir,
				reach:   &reachCheck{kind: reachRef, ref: ref, ignore: []string{ref}},
				rewrite: shellJoin(replaceFlag(seg.Argv, []string{"-D", "-d", "--delete", "-f", "--force"}, "-d")) + "   # merged-only delete, or tag it first",
			}
		}
		if g.has("-M") {
			name := lastOperand(g.operands)
			if name == "" {
				return nil
			}
			ref := "refs/heads/" + name
			return &finding{
				label: "git branch -M " + name, dir: g.dir,
				reach:   &reachCheck{kind: reachRef, ref: ref, ignore: []string{ref}},
				rewrite: shellJoin(replaceFlag(seg.Argv, []string{"-M"}, "-m")) + "   # refuses if the name is taken",
			}
		}
		return nil

	case "rm":
		if g.has("--cached") {
			return nil // unstages only; the file stays on disk
		}
		return &finding{
			label: "git rm", haz: hazTracked | hazUntracked, dir: g.dir,
			paths:   g.operands,
			rewrite: "git stash push -u -- " + shellJoin(g.operands),
		}

	case "update-ref":
		if !g.has("-d") {
			return nil
		}
		ref := lastOperand(g.operands)
		if ref == "" {
			return nil
		}
		if isProtectedRef(ref) {
			return protectedRefFinding(g.dir, "git update-ref -d "+ref)
		}
		return &finding{
			label: "git update-ref -d " + ref, dir: g.dir,
			reach:   &reachCheck{kind: reachRef, ref: ref, ignore: []string{ref}},
			rewrite: "git tag archive/<name> " + ref + " && " + orig + "   # keep a pointer, then delete",
		}

	case "worktree":
		if g.sub != "remove" || !g.has("-f", "--force") {
			return nil // without --force git already refuses a dirty worktree
		}
		path := ""
		if len(g.operands) > 1 {
			path = joinDir(g.dir, g.operands[len(g.operands)-1])
		}
		return &finding{
			label: "git worktree remove --force", dir: g.dir,
			reach:   &reachCheck{kind: reachWorktree, path: path},
			rewrite: "git worktree remove <path>   # refuses while the worktree is dirty",
		}

	}
	return nil
}

// lastOperand returns the final statically-known operand.
func lastOperand(operands []terminal.Word) string {
	for i := len(operands) - 1; i >= 0; i-- {
		if operands[i].Static && operands[i].Text != "" {
			return operands[i].Text
		}
	}
	return ""
}

// replaceFlag swaps the earliest destructive flag it finds for a safe flag and
// drops the rest, so the suggested command is the user's own command.
func replaceFlag(argv []terminal.Word, remove []string, add string) []terminal.Word {
	drop := set.New[string]()
	for _, r := range remove {
		drop.Add(r)
	}
	out := make([]terminal.Word, 0, len(argv)+1)
	added := false
	for _, a := range argv {
		if drop.Contains(a.Text) {
			if !added {
				out = append(out, terminal.Word{Text: add, Static: true})
				added = true
			}
			continue
		}
		out = append(out, a)
	}
	if !added {
		out = append(out, terminal.Word{Text: add, Static: true})
	}
	return out
}

// shellJoin renders argv back into something copy-pasteable.
func shellJoin(argv []terminal.Word) string {
	parts := make([]string, 0, len(argv))
	for _, a := range argv {
		parts = append(parts, shellQuote(a.Text))
	}
	return strings.Join(parts, " ")
}

func shellQuote(s string) string {
	if s == "" {
		return "''"
	}
	if strings.ContainsAny(s, " \t\n'\"\\$`&|;<>()*?[]{}!#~") {
		return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
	}
	return s
}
