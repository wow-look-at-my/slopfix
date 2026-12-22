package bashclean

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The cases live in commands.xml, beside the entry each covers.
func TestEveryCommandCase(t *testing.T) {
	doc, err := parseCommandsXML(commandsXML)
	require.NoError(t, err)
	tests := doc.Tests
	for _, r := range doc.Rewrites {
		tests = append(tests, r.Tests...)
	}
	for _, d := range doc.Denies {
		tests = append(tests, d.Tests...)
	}
	require.NotEmpty(t, tests)
	for _, c := range tests {
		t.Run(c.Cmd, func(t *testing.T) {
			got := Clean(c.Cmd)
			assert.Equal(t, c.Deny, got.Reason)
			switch {
			case c.Deny != "":
				assert.True(t, got.Denied)
			case c.Keep:
				assert.Equal(t, c.Cmd, strings.TrimSpace(got.Command))
			default:
				assert.Equal(t, strings.TrimSpace(c.Want), strings.TrimSpace(got.Command))
			}
		})
	}
}

// A rewrite must settle: its own output matches no entry.
func TestARewrittenCommandIsNotRewrittenAgain(t *testing.T) {
	doc, err := parseCommandsXML(commandsXML)
	require.NoError(t, err)
	for _, r := range doc.Rewrites {
		for _, c := range r.Tests {
			if want := strings.TrimSpace(c.Want); want != "" {
				assert.Equal(t, want, strings.TrimSpace(Clean(want).Command))
			}
		}
	}
}

func TestTheCommandTableRefusesABrokenEntry(t *testing.T) {
	const rewrite = `<rewrite rule="r" from="%from" to="%to" rest="keep"><test cmd="a" keep="true"/></rewrite>`
	entry := func(from, to string) string {
		return strings.NewReplacer("%from", from, "%to", to).Replace(rewrite)
	}
	for name, c := range map[string]struct{ body, want string }{
		"a class nobody defines":        {entry("a {id}", "b"), `word class "id"`},
		"a capture from= does not make": {entry("a", "b {id}"), "does not capture"},
		"two entries of one form":       {entry("a", "b") + entry("a", "c"), "repeats the one"},
		"a program pattern that breaks": {`<deny rule="r" command="("><reason>no</reason></deny>`, "missing closing"},
		"a refusal with no text":        {`<deny rule="r"><reason> </reason></deny>`, "reason"},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := loadCommands([]byte(`<commands case="sensitive">` + c.body + `</commands>`))
			require.ErrorContains(t, err, c.want)
		})
	}
}

// Every refusal the rules make has its text in the table.
func TestEveryRefusalHasAReason(t *testing.T) {
	for _, rule := range []string{ruleHeredoc, ruleGitRM, ruleTruncateZero, ruleRMFlag, ruleToolchainCapture} {
		assert.NotEmpty(t, denyReason(rule), rule)
	}
}
