// programs.go loads programs.xml, which says how to read a command's arguments.

package terminal

import (
	_ "embed"
	"encoding/xml"
	"fmt"
	"slices"
	"strings"
	"sync"

	"github.com/wow-look-at-my/go-containers/set"
	"github.com/wow-look-at-my/slopfix/table"
	"github.com/wow-look-at-my/slopfix/xmlcheck"
)

//go:embed programs.xml
var programsXML []byte

//go:embed programs.xsd
var programsSchema []byte

// commaList is a comma-separated attribute.
type commaList []string

// UnmarshalXMLAttr reads the attribute.
func (l *commaList) UnmarshalXMLAttr(attr xml.Attr) error {
	*l = splitList(attr.Value)
	return nil
}

// Condition is when an entry applies: one of Needs, and none of Unless.
type Condition struct {
	Needs  commaList `xml:"needs,attr"`
	Unless commaList `xml:"unless,attr"`
}

// Holds asks has about each flag. "--" stands for the separator.
func (c Condition) Holds(has func(flag string) bool) bool {
	for _, f := range c.Unless {
		if has(f) {
			return false
		}
	}
	for _, f := range c.Needs {
		if has(f) {
			return true
		}
	}
	return len(c.Needs) == 0
}

type wrapperSpec struct {
	ValueFlags  commaList `xml:"valueFlags,attr"`
	Assignments bool      `xml:"assignments,attr"`
	Operands    int       `xml:"operands,attr"`
	Subcommands commaList `xml:"subcommands,attr"`
	LookupFlags string    `xml:"lookupFlags,attr"`
	Flags       *bool     `xml:"flags,attr"`
}

type writeSpec struct {
	Condition
	Route      string    `xml:"route,attr"`
	Subcommand string    `xml:"subcommand,attr"`
	File       commaList `xml:"file,attr"`
	Dir        commaList `xml:"dir,attr"`
	Operand    string    `xml:"operand,attr"`
	Assignment string    `xml:"assignment,attr"`
}

// Program is how to read one program's arguments.
type Program struct {
	Names           commaList    `xml:"name,attr"`
	Kind            string       `xml:"kind,attr"`
	ValueFlags      commaList    `xml:"valueFlags,attr"`
	EvalFlags       commaList    `xml:"evalFlags,attr"`
	EvalSubcommands commaList    `xml:"evalSubcommands,attr"`
	Formats         commaList    `xml:"formats,attr"`
	InPlace         bool         `xml:"inPlace,attr"`
	WritesNothing   bool         `xml:"writesNothing,attr"`
	Wrapper         *wrapperSpec `xml:"wrapper"`
	Writes          []writeSpec  `xml:"write"`
}

// The kinds a program can have.
const (
	KindShell       = "shell"
	KindEditor      = "editor"
	KindInterpreter = "interpreter"
	KindAwk         = "awk"
	KindCopy        = "copy"
	KindLink        = "link"
)

// VerbWrite is content a git verb puts in the tree or the object store.
type VerbWrite struct {
	Condition
	Route       string `xml:"route,attr"`
	MinOperands int    `xml:"minOperands,attr"`
	Pathspec    bool   `xml:"pathspec,attr"`
}

// Destroys is content a git verb can lose.
type Destroys struct {
	Condition
	Label   string    `xml:"label,attr"`
	Sub     string    `xml:"sub,attr"`
	Loses   commaList `xml:"loses,attr"`
	Reach   string    `xml:"reach,attr"`
	Instead string    `xml:"instead,attr"`
}

// GitVerb is how to read one git verb.
type GitVerb struct {
	Names      commaList   `xml:"name,attr"`
	ValueFlags commaList   `xml:"valueFlags,attr"`
	Writes     []VerbWrite `xml:"write"`
	Destroys   []Destroys  `xml:"destroys"`
}

type statusRead struct {
	Command string    `xml:"command,attr"`
	Unless  commaList `xml:"unless,attr"`
}

// Marker is text whose presence in an unreadable command refuses it.
type Marker struct {
	Text  string `xml:"text,attr"`
	Label string `xml:"label,attr"`
}

type programTable struct {
	Programs []*Program `xml:"program"`
	Git      struct {
		ValueFlags commaList  `xml:"valueFlags,attr"`
		Verbs      []*GitVerb `xml:"verb"`
	} `xml:"git"`
	StatusReads []statusRead `xml:"statusRead"`
	Triggers    []Marker     `xml:"trigger"`
	Markers     []Marker     `xml:"marker"`
	WordSets    []struct {
		Name string `xml:"name,attr"`
		Text string `xml:",chardata"`
	} `xml:"words"`

	byName map[string]*Program
	byVerb map[string]*GitVerb
	words  map[string]set.Set[string]
}

func loadPrograms(raw []byte) (*programTable, error) {
	t := &programTable{byName: map[string]*Program{}, byVerb: map[string]*GitVerb{}, words: map[string]set.Set[string]{}}
	if err := xml.Unmarshal(table.Readable(raw), t); err != nil {
		return nil, err
	}
	for _, p := range t.Programs {
		for _, name := range p.Names {
			t.byName[name] = p
		}
	}
	for _, v := range t.Git.Verbs {
		for _, name := range v.Names {
			t.byVerb[name] = v
		}
	}
	for _, w := range t.WordSets {
		t.words[w.Name] = set.Of(strings.Fields(w.Text)...)
	}
	return t, nil
}

var programs = sync.OnceValue(func() *programTable {
	t, err := loadPrograms(programsXML)
	if err != nil {
		panic("terminal: programs.xml: " + err.Error())
	}
	return t
})

// noProgram reads a program the table does not list.
var noProgram = &Program{}

// ProgramNamed is how to read the arguments of a program, and whether the
// table lists it.
func ProgramNamed(name string) (*Program, bool) {
	if p, ok := programs().byName[name]; ok {
		return p, true
	}
	return noProgram, false
}

// GitVerbNamed is how to read a git verb. A verb the table does not list has
// no entries.
func GitVerbNamed(name string) GitVerb {
	if v, ok := programs().byVerb[name]; ok {
		return *v
	}
	return GitVerb{}
}

// GitOptionTakesValue reports a git option before the verb whose value is the
// next word.
func GitOptionTakesValue(flag string) bool {
	return slices.Contains(programs().Git.ValueFlags, flag)
}

// WordSet is a set of words the table names.
func WordSet(name string) set.Set[string] {
	w, ok := programs().words[name]
	if !ok {
		panic("terminal: programs.xml has no <words> named " + name)
	}
	return w
}

// CanLoseWork reports whether raw text could hold a command that loses work.
// It is a cheap gate before the parser, so it may say yes for nothing.
func CanLoseWork(command string) bool {
	for _, m := range programs().Triggers {
		if strings.Contains(command, m.Text) {
			return true
		}
	}
	return false
}

// DestructiveText names what raw text could destroy, for a command that does
// not parse.
func DestructiveText(command string) (string, bool) {
	for _, m := range programs().Markers {
		if strings.Contains(command, m.Text) {
			return m.Label, true
		}
	}
	return "", false
}

// ProgramsSpec is what programs.xml is held to.
func ProgramsSpec() xmlcheck.Spec {
	named := func(attr string) xmlcheck.Elem {
		return xmlcheck.Elem{Keys: []xmlcheck.Key{{Attrs: []string{attr}, Split: true}}}
	}
	return xmlcheck.Spec{
		Schema: programsSchema,
		Elems: map[string]xmlcheck.Elem{
			"programs":   {Case: true},
			"program":    named("name"),
			"verb":       named("name"),
			"words":      named("name"),
			"statusRead": {Keys: []xmlcheck.Key{{Attrs: []string{"command"}}}},
			"trigger":    {Keys: []xmlcheck.Key{{Attrs: []string{"text"}}}},
			"marker":     {Keys: []xmlcheck.Key{{Attrs: []string{"text"}}}},
		},
		Entry: checkProgramEntry,
	}
}

// losable are the kinds of content a <destroys> can name.
var losable = set.Of("tracked", "untracked", "ignored", "stash")

// checkProgramEntry answers what a schema cannot say.
func checkProgramEntry(n *xmlcheck.Node, _ bool) []string {
	switch n.Name {
	case "destroys":
		if (n.Attrs["loses"] == "") == (n.Attrs["reach"] == "") {
			return []string{"a <destroys> needs one of loses, reach"}
		}
		for _, l := range splitList(n.Attrs["loses"]) {
			if !losable.Contains(l) {
				return []string{fmt.Sprintf("loses= does not know %q", l)}
			}
		}
	case "write":
		if n.Parent != nil && n.Parent.Name == "program" {
			for _, a := range []string{"file", "dir", "operand", "assignment"} {
				if n.Attrs[a] != "" {
					return nil
				}
			}
			return []string{"a <write> of a program needs one of file, dir, operand, assignment"}
		}
	}
	return nil
}

// ValidatePrograms holds a programs.xml to ProgramsSpec.
func ValidatePrograms(raw []byte) error {
	return xmlcheck.Run(ProgramsSpec(), xmlcheck.File{Name: "terminal/programs.xml", Raw: raw})
}

// init stops the binary at start-up when the embedded table is invalid.
func init() {
	if err := ValidatePrograms(programsXML); err != nil {
		panic("terminal: " + err.Error())
	}
}
