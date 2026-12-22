// statusread.go finds the commands that only ask GitHub for a current state.

package terminal

import (
	"regexp"
	"slices"
	"strings"
)

var statementStart = regexp.MustCompile(`(^|[|;&(]\s*|&&\s*|\|\|\s*)$`)

// StatusReads returns the text of each status command cmd runs, from its command word to the end of that statement.
// The bound is what makes the subject the command's own: it must sit in the arguments of the GitHub read itself.
func StatusReads(cmd string) []string {
	lower := strings.ToLower(cmd)
	var out []string
	for _, want := range programs().StatusReads {
		for i := 0; ; {
			j := strings.Index(lower[i:], want.Command)
			if j < 0 {
				break
			}
			at := i + j
			i = at + len(want.Command)
			if !statementStart.MatchString(lower[:at]) || slices.Contains(want.Unless, firstOperand(lower[i:])) {
				continue
			}
			out = append(out, cmd[at:at+statementLen(cmd[at:])])
		}
	}
	return out
}

// firstOperand is the first word of rest that is not a flag, or "".
func firstOperand(rest string) string {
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
