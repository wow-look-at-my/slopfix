// rewrite.go applies the <rewrite> entries of rules.xml to a parsed command.

package autoallow

import (
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"

	"github.com/wow-look-at-my/slopfix/shellwalk"
	"mvdan.cc/sh/v3/syntax"
)

type xmlRewrite struct {
	Rule     string       `xml:"rule,attr"`
	To       string       `xml:"to,attr"`
	Operand  string       `xml:"operand,attr"`
	Rest     bool         `xml:"rest,attr"`
	Needs    string       `xml:"needs,attr"`
	Keep     string       `xml:"keep,attr"`
	Drop     string       `xml:"drop,attr"`
	JSON     string       `xml:"json,attr"`
	JSONOnly bool         `xml:"jsonOnly,attr"`
	Examples []xmlExample `xml:"example"`
}

type xmlExample struct {
	Command string `xml:"cmd,attr"`
	Becomes string `xml:"becomes,attr"`
}

// flagUse is what a rewrite does with one flag.
type flagUse struct {
	value, needed, keep, json bool
}

// rewrite turns the command its path of rule names spells into another.
type rewrite struct {
	rule     string
	path     [][]string
	to       []string
	operand  *regexp.Regexp
	rest     bool
	flags    map[string]flagUse
	needed   int
	jsonOnly bool
}

var rewrites = sync.OnceValues(func() ([]rewrite, error) {
	r, err := shipped()
	return r.Rewrites, err
})

// RewriteRules names the rewrites of the shipped table, in table order.
func RewriteRules() []string {
	table, err := rewrites()
	if err != nil {
		return nil
	}
	var names []string
	for _, r := range table {
		if !slices.Contains(names, r.rule) {
			names = append(names, r.rule)
		}
	}
	return names
}

// RewriteAll applies the shipped rewrites of one rule to every call in n.
func RewriteAll(n syntax.Node, rule string) {
	table, err := rewrites()
	if err != nil {
		return
	}
	read := readByProgram(n)
	syntax.Walk(n, func(n syntax.Node) bool {
		c, ok := n.(*syntax.CallExpr)
		if !ok {
			return true
		}
		for _, r := range table {
			if r.rule != rule {
				continue
			}
			if args := r.apply(c.Args, read[c]); args != nil {
				c.Args = args
				break
			}
		}
		return true
	})
}

// readByProgram finds the calls whose output a program reads: the stages
// before the last one of a pipeline, and all of a substitution.
func readByProgram(n syntax.Node) map[*syntax.CallExpr]bool {
	read := map[*syntax.CallExpr]bool{}
	mark := func(n syntax.Node) {
		syntax.Walk(n, func(n syntax.Node) bool {
			if c, ok := n.(*syntax.CallExpr); ok {
				read[c] = true
			}
			return true
		})
	}
	syntax.Walk(n, func(n syntax.Node) bool {
		switch x := n.(type) {
		case *syntax.BinaryCmd:
			if x.Op == syntax.Pipe || x.Op == syntax.PipeAll {
				mark(x.X)
			}
		case *syntax.CmdSubst, *syntax.ProcSubst:
			mark(x)
		}
		return true
	})
	return read
}

// plainWord is text a shell reads back as one literal word.
var plainWord = regexp.MustCompile(`^[A-Za-z0-9_./:@+-]+$`)

// apply is the rewritten argument list, or nil when the command is not one r
// covers in full. A flag the table does not list may change the question.
func (r rewrite) apply(args []*syntax.Word, read bool) []*syntax.Word {
	if len(args) < len(r.path) || (r.jsonOnly && read) {
		return nil
	}
	for i, names := range r.path {
		w := shellwalk.WordText(args[i])
		if !w.Static || !slices.Contains(names, w.Text) {
			return nil
		}
	}
	args = args[len(r.path):]
	if r.rest {
		return append(literals(r.to), args...)
	}

	var kept []*syntax.Word
	var groups []string
	needed := 0
	for i := 0; i < len(args); i++ {
		w := shellwalk.WordText(args[i])
		if !w.Static {
			return nil
		}
		if !strings.HasPrefix(w.Text, "-") {
			if r.operand == nil || groups != nil {
				return nil
			}
			if groups = r.operand.FindStringSubmatch(w.Text); groups == nil {
				return nil
			}
			continue
		}
		name, _, glued := strings.Cut(w.Text, "=")
		use, known := r.flags[name]
		if !known || (glued && !use.value) || (use.json && read) {
			return nil
		}
		words := args[i : i+1]
		if use.value && !glued {
			if i+1 == len(args) {
				return nil
			}
			words = args[i : i+2]
			i++
		}
		if use.needed {
			needed++
		}
		if use.keep {
			kept = append(kept, words...)
		}
	}
	if needed < r.needed || (r.operand != nil && groups == nil) {
		return nil
	}
	to := slices.Clone(r.to)
	for g := 1; g < len(groups); g++ {
		if groups[g] != "" && !plainWord.MatchString(groups[g]) {
			return nil
		}
		for i := range to {
			to[i] = strings.ReplaceAll(to[i], "{"+strconv.Itoa(g)+"}", groups[g])
		}
	}
	return append(literals(to), kept...)
}

func literals(words []string) []*syntax.Word {
	out := make([]*syntax.Word, len(words))
	for i, w := range words {
		out[i] = &syntax.Word{Parts: []syntax.WordPart{&syntax.Lit{Value: w}}}
	}
	return out
}

var placeholder = regexp.MustCompile(`\{([^}]*)\}`)

// compile reads one entry. path is the names of the rules it sits in.
func (x xmlRewrite) compile(path [][]string) (rewrite, error) {
	r := rewrite{
		rule: x.Rule, path: path, to: strings.Fields(x.To), rest: x.Rest,
		flags: map[string]flagUse{}, jsonOnly: x.JSONOnly,
	}
	groups := 0
	if x.Operand != "" {
		re, err := regexp.Compile("^(?:" + x.Operand + ")$")
		if err != nil {
			return r, err
		}
		r.operand, groups = re, re.NumSubexp()
	}
	for _, m := range placeholder.FindAllStringSubmatch(x.To, -1) {
		if n, err := strconv.Atoi(m[1]); err != nil || n < 1 || n > groups {
			return r, fmt.Errorf("to= names %s, which operand= does not capture", m[0])
		}
	}
	for _, list := range []struct {
		names string
		use   flagUse
	}{
		{x.Needs, flagUse{needed: true}},
		{x.Keep, flagUse{keep: true}},
		{x.Drop, flagUse{}},
		{x.JSON, flagUse{json: true}},
	} {
		for _, f := range splitList(list.names) {
			use := list.use
			f, use.value = strings.CutSuffix(f, "=")
			if _, twice := r.flags[f]; twice {
				return r, fmt.Errorf("lists the flag %s twice", f)
			}
			r.flags[f] = use
			if use.needed {
				r.needed++
			}
		}
	}
	return r, nil
}

// collectRewrites reads the entries of a rule and of the rules inside it.
func collectRewrites(xc xmlCommand, above [][]string) ([]rewrite, error) {
	path := append(slices.Clone(above), splitList(xc.Name))
	var out []rewrite
	for _, x := range xc.Rewrites {
		r, err := x.compile(path)
		if err != nil {
			return nil, fmt.Errorf("the rewrite of %s: %w", xc.Name, err)
		}
		out = append(out, r)
	}
	for _, sub := range xc.Subcommands {
		inner, err := collectRewrites(sub, path)
		if err != nil {
			return nil, err
		}
		out = append(out, inner...)
	}
	return out, nil
}

// RefusalText is what the table says for a refusal that code decides.
func RefusalText(rule string) string {
	r, err := shipped()
	if err != nil {
		return ""
	}
	return r.RefusalTexts[rule]
}
