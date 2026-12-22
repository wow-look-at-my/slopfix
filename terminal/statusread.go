// statusread.go finds the commands that only ask GitHub for a current state.

package terminal

import (
	"regexp"
	"strings"

	"github.com/wow-look-at-my/go-containers/set"
)

// statusReadCommands ask what state something is in now. Every entry runs
// `gh`: `git` reads local objects.
var statusReadCommands = []string{
	"gh wait-ci",
	"gh pr view",
	"gh pr checks",
	"gh pr status",
	"gh pr list",
	"gh run view",
	"gh run list",
	"gh run watch",
}

// contentSubcommands read a run's OUTPUT rather than its state, which a
// finished run does not change.
var contentSubcommands = set.Of(
	"log", "grep", "annotations", "artifacts", "jobs", "workflows",
)

var statementStart = regexp.MustCompile(`(^|[|;&(]\s*|&&\s*|\|\|\s*)$`)

// StatusReads returns the text of each status command cmd runs, from its command word to the end of that statement.
// The bound is what makes the subject the command's own: it must sit in the arguments of the GitHub read itself.
func StatusReads(cmd string) []string {
	lower := strings.ToLower(cmd)
	var out []string
	for _, want := range statusReadCommands {
		for i := 0; ; {
			j := strings.Index(lower[i:], want)
			if j < 0 {
				break
			}
			at := i + j
			i = at + len(want)
			if !statementStart.MatchString(lower[:at]) {
				continue
			}
			if want == "gh wait-ci" && contentSubcommands.Contains(afterWaitCI(lower, at)) {
				continue
			}
			out = append(out, cmd[at:at+statementLen(cmd[at:])])
		}
	}
	return out
}

// afterWaitCI is the subcommand word following `gh wait-ci`, or "" when the
// command names none.
func afterWaitCI(lower string, at int) string {
	rest := strings.TrimSpace(lower[at+len("gh wait-ci"):])
	for _, f := range strings.Fields(rest) {
		if strings.HasPrefix(f, "-") {
			continue
		}
		return f
	}
	return ""
}

// statementLen is how far a statement runs from the start of s: anything that begins a new command ends it.
func statementLen(s string) int {
	for i := range len(s) {
		switch s[i] {
		case ';', '\n', '|', '&', ')', '`':
			return i
		}
	}
	return len(s)
}
