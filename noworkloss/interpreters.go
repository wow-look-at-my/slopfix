// An interpreter handed a script writes whatever the script says, and the script is not something this hook can resolve.

package noworkloss

import (
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/wow-look-at-my/slopfix/terminal"
)

// An interpreter handed a script writes whatever the script says, and the script
// is not something this hook can resolve. Distinct shapes follow: an inline
// script denies wherever it runs, because its targets are unknowable; a script
// FILE is followed when it is shell (see segment.go) and judged by where it
// lives when it is not.


func interpreterWrites(seg terminal.Segment, name string, rest []terminal.Word, roots []string) ([]write, bool) {
	name = stripVersion(name)
	p, _ := terminal.ProgramNamed(name)
	switch p.Kind {
	case terminal.KindEditor:
		return editorWrites(seg, name, p, rest), true
	case terminal.KindInterpreter:
	default:
		return nil, false
	}
	for _, a := range rest {
		for _, f := range p.EvalFlags {
			if a.Text == f || strings.HasPrefix(a.Text, f+"=") {
				return []write{{route: name + " " + f, opaque: "an inline " + name + " script; the files it writes are named in code this hook cannot resolve"}}, true
			}
		}
		// `deno eval` and the like put the program behind a subcommand.
		if slices.Contains(p.EvalSubcommands, a.Text) {
			return []write{{route: name + " " + a.Text, opaque: "an inline " + name + " script; the files it writes are named in code this hook cannot resolve"}}, true
		}
		if a.Text == "-" {
			return []write{{route: name + " -", opaque: "a " + name + " script read from stdin, which is not in the command text"}}, true
		}
	}
	// A pipe or a `< file` redirect only carries a SCRIPT when the interpreter
	// was given nothing else to run. A named script means stdin is its input.
	if seg.StdinScript && !terminal.NamesAScript(rest) {
		return []write{{route: name + " (stdin)", opaque: "a " + name + " script piped in on stdin, which is not in the command text"}}, true
	}
	return scratchScriptWrites(seg, name, rest, roots), true
}

// scratchScriptWrites closes the write-elsewhere-then-run route. The Write tool
// aimed at /tmp is allowed, so running that file is the half that puts its
// content into the tree. A script that lives inside the tree is not this -- it
// got there through Write or Edit and is visible in the diff. A system script
// is the tool it belongs to, so only a scratch script denies.
func scratchScriptWrites(seg terminal.Segment, name string, rest []terminal.Word, roots []string) []write {
	_, operands := terminal.ScanFlagless(rest)
	for _, o := range operands {
		if !o.Static {
			return []write{{route: name, opaque: "a " + name + " script path built from an expansion, so what it runs is not in the command text"}}
		}
		p := terminal.Abs(seg.Cwd, o.Text)
		if _, guarded := insideGuarded(roots, p); guarded {
			break // a script in the tree got there through Write or Edit
		}
		if isSessionScratchpad(p) {
			break // the harness tells the session to put temp files here
		}
		if p != "" && isScratchPath(p) {
			return []write{{route: name + " " + o.Text, opaque: "a " + name + " script under a temporary directory; write the file with Write or Edit instead of generating it from a scratch script"}}
		}
		break // the leading operand is the script; the rest are its arguments
	}
	return nil
}

func editorWrites(seg terminal.Segment, name string, p *terminal.Program, rest []terminal.Word) []write {
	flags, operands := p.ScanArgs(rest)
	if len(operands) > 0 {
		return []write{{route: name, paths: operands, dir: seg.Cwd}}
	}
	// No file operand and a script to run means the target is named inside the
	// script. No file and no script means the invocation edits nothing at all --
	// `emacs --version` is not an editing session.
	for _, f := range []string{"-c", "--command", "--eval", "--batch", "--script", "-s"} {
		if _, ok := flags[f]; ok {
			return []write{{route: name, opaque: "an " + name + " session whose target file is named in its script rather than on the command line"}}
		}
	}
	if seg.StdinScript {
		return []write{{route: name, opaque: "an " + name + " session driven from stdin, so its target file is not in the command text"}}
	}
	return nil
}

// isSessionScratchpad recognises the directory the harness ITSELF tells a
// session to use for temporary files. A denial of the scripts there would
// refuse the documented workflow. It needs a "scratchpad" segment under
// an ancestor named claude, so an ordinary /tmp/scratchpad does not qualify.
func isSessionScratchpad(p string) bool {
	if p == "" || !isScratchPath(p) {
		return false
	}
	segs := strings.Split(filepath.Clean(p), string(filepath.Separator))
	claude := false
	for _, s := range segs {
		if s == "claude" || strings.HasPrefix(s, "claude-") || strings.HasPrefix(s, "claude_") {
			claude = true
			continue
		}
		if claude && s == "scratchpad" {
			return true
		}
	}
	return false
}

// scratch directories: the places a file can appear without any review.
func isScratchPath(p string) bool {
	dirs := []string{"/tmp", "/var/tmp", "/dev/shm"}
	if t := os.Getenv("TMPDIR"); t != "" {
		dirs = append(dirs, filepath.Clean(t))
	}
	for _, d := range dirs {
		if p == d || strings.HasPrefix(p, d+string(filepath.Separator)) {
			return true
		}
	}
	return false
}

// stripVersion turns a versioned interpreter name into the tool, so a rule is
// written for the tool instead of for every installed version.
func stripVersion(name string) string {
	trimmed := strings.TrimRight(name, "0123456789.")
	if trimmed == "" {
		return strings.ToLower(name)
	}
	return strings.ToLower(trimmed)
}

