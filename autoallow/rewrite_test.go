package autoallow

import (
	"encoding/xml"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/wow-look-at-my/slopfix/table"
	"mvdan.cc/sh/v3/syntax"
)

func rewritten(t *testing.T, command string) (string, string) {
	t.Helper()
	f, err := syntax.NewParser().Parse(strings.NewReader(command), "")
	require.NoError(t, err)
	print := func() string {
		var b strings.Builder
		require.NoError(t, syntax.NewPrinter().Print(&b, f))
		return strings.TrimSpace(b.String())
	}
	before := print()
	for _, rule := range RewriteRules() {
		RewriteAll(f, rule)
	}
	return before, print()
}

// The examples live beside their rewrite, and each runs against the whole table.
func TestRewriteExamples(t *testing.T) {
	var xr xmlRules
	require.NoError(t, xml.Unmarshal(table.Readable(rulesXML), &xr))
	ran := 0
	var walk func([]xmlCommand)
	walk = func(rules []xmlCommand) {
		for _, r := range rules {
			for _, rw := range r.Rewrites {
				for _, ex := range rw.Examples {
					ran++
					before, after := rewritten(t, ex.Command)
					want := ex.Becomes
					if want == "" {
						want = before
					}
					assert.Equal(t, want, after, ex.Command)
				}
			}
			walk(r.Subcommands)
		}
	}
	walk(xr.Allow.Rules)
	walk(xr.Ask.Rules)
	walk(xr.Deny.Rules)
	require.Positive(t, ran)
}

// A new command that another entry matches would never settle.
func TestARewriteSettles(t *testing.T) {
	for _, command := range []string{"gh pr checks 42", "gh run view 1 --log", "docker compose restart api"} {
		_, once := rewritten(t, command)
		_, twice := rewritten(t, once)
		assert.Equal(t, once, twice, command)
	}
}

func TestEveryRefusalSaysSomething(t *testing.T) {
	for _, rule := range []string{"heredoc", "git_rm", "truncate_zero", "rm_flag", "toolchain_capture"} {
		assert.NotEmpty(t, RefusalText(rule), rule)
	}
}

func TestABadRewriteStopsTheTable(t *testing.T) {
	for name, c := range map[string]struct{ attrs, want string }{
		"a pattern that does not compile":  {`to="b" operand="("`, "missing closing"},
		"a group the operand lacks":        {`to="b {2}" operand="(x)"`, "does not capture"},
		"a placeholder with no operand":    {`to="b {1}"`, "does not capture"},
		"a flag in two lists":              {`to="b" keep="-R=" drop="-R"`, "twice"},
		"a rewrite that names no new form": {`rest="true"`, `"to"`},
	} {
		body := `<allow><rule name="a"><rewrite rule="r" ` + c.attrs + `><example cmd="a" becomes=""/></rewrite></rule></allow>`
		assert.ErrorContains(t, validate(` case="sensitive"`, body), c.want, name)
	}
}
