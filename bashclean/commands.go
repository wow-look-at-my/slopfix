// commands.go applies commands.xml: command rewrites, banned programs and
// refusal texts.

package bashclean

import (
	_ "embed"
	"encoding/xml"
	"fmt"
	"regexp"
	"strings"

	"github.com/wow-look-at-my/slopfix/table"
	"github.com/wow-look-at-my/slopfix/xmlcheck"
	"mvdan.cc/sh/v3/syntax"
)

var (
	//go:embed commands.xml
	commandsXML []byte
	//go:embed commands.xsd
	commandsSchema []byte
)

type xmlCommandTest struct {
	Cmd  string `xml:"cmd,attr"`
	Keep bool   `xml:"keep,attr"`
	Deny string `xml:"deny,attr"`
	Want string `xml:",chardata"`
}

type xmlCommands struct {
	Tests []xmlCommandTest `xml:"test"`
	Words []struct {
		Name    string `xml:"name,attr"`
		Pattern string `xml:"pattern,attr"`
	} `xml:"word"`
	Rewrites []struct {
		Rule  string           `xml:"rule,attr"`
		From  string           `xml:"from,attr"`
		To    string           `xml:"to,attr"`
		Rest  string           `xml:"rest,attr"`
		Drop  string           `xml:"drop,attr"`
		Tests []xmlCommandTest `xml:"test"`
	} `xml:"rewrite"`
	Denies []struct {
		Rule    string           `xml:"rule,attr"`
		Command string           `xml:"command,attr"`
		Reason  string           `xml:"reason"`
		Tests   []xmlCommandTest `xml:"test"`
	} `xml:"deny"`
}

type commandRewrite struct {
	rule string
	// head matches the leading words in order. flags match anywhere after them.
	head  []*regexp.Regexp
	flags []string
	to    []string
	rest  string
	// drop maps a discarded flag to whether it takes a value.
	drop map[string]bool
}

type commandBan struct {
	rule string
	name *regexp.Regexp
}

type commandTable struct {
	rewrites []commandRewrite
	bans     []commandBan
	reasons  map[string]string
}

var commands = mustLoadCommands(commandsXML)

// CommandsSpec is what commands.xml is held to. commands.xsd owns its shape.
func CommandsSpec() xmlcheck.Spec {
	return xmlcheck.Spec{
		Schema: commandsSchema,
		Elems: map[string]xmlcheck.Elem{
			"commands": {Case: true},
			"word":     {Keys: []xmlcheck.Key{{Attrs: []string{"name"}}}},
			"rewrite":  {Keys: []xmlcheck.Key{{Attrs: []string{"from"}}}},
			"deny":     {Keys: []xmlcheck.Key{{Attrs: []string{"rule"}}}},
		},
		Test: xmlcheck.TestDef{Elem: "test", In: "cmd", Out: []string{"keep", "deny"}, Body: true, EmptyOut: true},
	}
}

// mustLoadCommands panics on an invalid table, so a broken file stops the
// binary at its first start.
func mustLoadCommands(raw []byte) commandTable {
	t, err := loadCommands(raw)
	if err != nil {
		panic("bashclean: " + err.Error())
	}
	return t
}

func parseCommandsXML(raw []byte) (xmlCommands, error) {
	var doc xmlCommands
	err := xml.Unmarshal(table.Readable(raw), &doc)
	return doc, err
}

func loadCommands(raw []byte) (commandTable, error) {
	t := commandTable{reasons: map[string]string{}}
	if err := xmlcheck.Run(CommandsSpec(), xmlcheck.File{Name: "bashclean/commands.xml", Raw: raw}); err != nil {
		return t, err
	}
	doc, err := parseCommandsXML(raw)
	if err != nil {
		return t, err
	}
	classes := map[string]string{}
	for _, w := range doc.Words {
		classes[w.Name] = w.Pattern
	}
	for _, x := range doc.Rewrites {
		r := commandRewrite{rule: x.Rule, to: strings.Fields(x.To), rest: x.Rest, drop: map[string]bool{}}
		captured := map[string]bool{}
		for _, field := range strings.Fields(x.From) {
			if strings.HasPrefix(field, "-") {
				r.flags = append(r.flags, field)
				continue
			}
			re, err := wordPattern(field, classes, captured)
			if err != nil {
				return t, fmt.Errorf("rewrite %q: %w", x.From, err)
			}
			r.head = append(r.head, re)
		}
		for _, m := range capture.FindAllStringSubmatch(x.To, -1) {
			if !captured[m[1]] {
				return t, fmt.Errorf("rewrite %q: to= names {%s}, which from= does not capture", x.From, m[1])
			}
		}
		for _, field := range strings.Fields(x.Drop) {
			name, valued := strings.CutSuffix(field, "=")
			r.drop[name] = valued
		}
		t.rewrites = append(t.rewrites, r)
	}
	for _, x := range doc.Denies {
		t.reasons[x.Rule] = strings.TrimSpace(x.Reason)
		if x.Command == "" {
			continue
		}
		re, err := regexp.Compile("^(?:" + x.Command + ")$")
		if err != nil {
			return t, fmt.Errorf("deny %q: %w", x.Rule, err)
		}
		t.bans = append(t.bans, commandBan{rule: x.Rule, name: re})
	}
	return t, nil
}

// capture reads {name} or {name:class}.
var capture = regexp.MustCompile(`\{([a-z]+)(?::([a-z]+))?\}`)

// wordPattern compiles one word of from=, and notes the names it captures.
func wordPattern(field string, classes map[string]string, captured map[string]bool) (*regexp.Regexp, error) {
	var b strings.Builder
	b.WriteString("^")
	at := 0
	for _, m := range capture.FindAllStringSubmatchIndex(field, -1) {
		b.WriteString(regexp.QuoteMeta(field[at:m[0]]))
		name := field[m[2]:m[3]]
		class := name
		if m[4] >= 0 {
			class = field[m[4]:m[5]]
		}
		pattern, ok := classes[class]
		if !ok {
			return nil, fmt.Errorf("{%s} names the word class %q, which the file does not define", name, class)
		}
		captured[name] = true
		fmt.Fprintf(&b, "(?P<%s>%s)", name, pattern)
		at = m[1]
	}
	b.WriteString(regexp.QuoteMeta(field[at:]))
	b.WriteString("$")
	return regexp.Compile(b.String())
}

// banned is the rule that refuses a program in f.
func (t commandTable) banned(f *syntax.File) (string, bool) {
	for _, ban := range t.bans {
		if hasStatementCall(f, func(c *syntax.CallExpr) bool {
			e, ok := effectiveCommand(c)
			return ok && ban.name.MatchString(e.name)
		}) {
			return ban.rule, true
		}
	}
	return "", false
}

// rules names each rewrite rule once, in file order.
func (t commandTable) rules() []string {
	var names []string
	for _, r := range t.rewrites {
		names = appendUnique(names, r.rule)
	}
	return names
}

// rewrite applies the first entry that matches c, when that entry is of rule.
func (t commandTable) rewrite(rule string, c *syntax.CallExpr) {
	for _, r := range t.rewrites {
		if args, ok := r.apply(c.Args); ok {
			if r.rule == rule {
				c.Args = args
			}
			return
		}
	}
}

func (r commandRewrite) apply(args []*syntax.Word) ([]*syntax.Word, bool) {
	if len(args) < len(r.head) {
		return nil, false
	}
	values := map[string]string{}
	for i, re := range r.head {
		s, ok := literal(args[i])
		if !ok {
			return nil, false
		}
		m := re.FindStringSubmatch(s)
		if m == nil {
			return nil, false
		}
		for j, name := range re.SubexpNames() {
			if name != "" {
				values[name] = m[j]
			}
		}
	}
	rest := r.dropped(args[len(r.head):])
	for _, flag := range r.flags {
		without := withoutFlag(rest, flag)
		if len(without) == len(rest) {
			return nil, false
		}
		rest = without
	}
	if r.rest == "none" && len(rest) > 0 || r.rest == "flags" && !onlyFlagsAndValues(rest) {
		return nil, false
	}
	out := make([]*syntax.Word, 0, len(r.to)+len(rest))
	for _, field := range r.to {
		out = append(out, word(capture.ReplaceAllStringFunc(field, func(ref string) string {
			return values[strings.Trim(ref, "{}")]
		})))
	}
	return append(out, rest...), true
}

// dropped is ws without the flags drop= lists, and without their values.
func (r commandRewrite) dropped(ws []*syntax.Word) []*syntax.Word {
	out := make([]*syntax.Word, 0, len(ws))
	for i := 0; i < len(ws); i++ {
		s, _ := literal(ws[i])
		name, _, attached := strings.Cut(s, "=")
		valued, listed := r.drop[name]
		switch {
		case !listed || attached && !valued:
			out = append(out, ws[i])
		case valued && !attached:
			i++
		}
	}
	return out
}

// onlyFlagsAndValues asks whether no remaining word is a POSITIONAL. A bare
// word right after a dash word is that flag's value, while a `--flag=value`
// carries its own. A positional blocks the rewrite, since it names a subject.
func onlyFlagsAndValues(ws []*syntax.Word) bool {
	for i, w := range ws {
		s, _ := literal(w)
		if strings.HasPrefix(s, "-") {
			continue
		}
		if i == 0 {
			return false
		}
		prev, _ := literal(ws[i-1])
		if !strings.HasPrefix(prev, "-") || strings.Contains(prev, "=") {
			return false
		}
	}
	return true
}

func withoutFlag(ws []*syntax.Word, name string) []*syntax.Word {
	out := []*syntax.Word{}
	for _, w := range ws {
		if !isWord(w, name) {
			out = append(out, w)
		}
	}
	return out
}
