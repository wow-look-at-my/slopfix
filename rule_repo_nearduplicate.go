// repo/near-duplicate: files with one name that hold almost the same lines.

package slopfix

import (
	"strconv"

	"github.com/wow-look-at-my/slopfix/ste"
)

// repo/near-duplicate: files with one name that hold almost the same lines. The
// repair deletes the duplicated functions, classes or prose from the later copy.
// It keeps what that copy alone holds and what its readers use. A file with
// nothing to delete is not reported.
func init() {
	head := fixtureHeader + "package tool\n\n"
	unique := "// Only answers the value nothing else answers.\n" +
		"func Only() int {\n" +
		"\treturn 2\n" +
		"}\n"
	RegisterRule(RuleSpec{
		ID:       IDNearDuplicate,
		Category: RuleRepo,
		Detect:   detectNearDuplicate,
		Autofix:  autofixNearDuplicate,
		Cases: []RuleCase{
			{Name: IDNearDuplicate, Files: map[string]string{
				"a/tool.go": head + sharedFunctions(),
				"b/tool.go": head + sharedFunctions() + unique,
			}},
			{Name: "a copied page", Files: map[string]string{
				"a/guide.md": "# Guide\n\n" + sharedSentences(),
				"b/guide.md": "# Guide\n\n" + sharedSentences() + "The second tool sends the result to the caller.\n",
			}},
			{Name: "copies of data and of units with no function", Unchanged: true, Files: map[string]string{
				"a/orders":   "a.cpp b.cpp m.cpp\na.cpp m.cpp b.cpp\n",
				"b/orders":   "a.cpp b.cpp m.cpp\na.cpp m.cpp b.cpp\n",
				"a/expect":   "exit 0\n",
				"b/expect":   "exit 0\n",
				"a/unit.cpp": "#include \"a.inl\"\n",
				"b/unit.cpp": "#include \"a.inl\"\n",
			}},
		},
	})
}

// detectNearDuplicate answers every copy the rule reports under root.
func detectNearDuplicate(c RuleCase) []ste.Finding { return treeFindings(c, IDNearDuplicate) }

// autofixNearDuplicate cuts the duplicated portions out of the later copy.
func autofixNearDuplicate(c RuleCase) RuleCase { return treeAutofix(c, IDNearDuplicate) }

// sharedSentences writes the prose both copies of a page hold.
func sharedSentences() string {
	out := ""
	for _, name := range []string{
		"index", "log", "cache", "queue", "table", "header", "config", "schema", "report", "token",
		"archive", "manifest", "catalog", "journal", "ledger", "backup", "summary", "profile", "record", "image",
	} {
		out += "The tool reads the " + name + " from the disk.\n\n"
	}
	return out
}

// sharedFunctions writes the function run both copies hold. The later copy adds
// one function of its own, which is what keeps the pair above the duplicate
// share. And what the repair leaves in place.
func sharedFunctions() string {
	out := ""
	for n := range 8 {
		name := "Reads" + strconv.Itoa(n)
		out += "// " + name + " reads the value the caller asked for.\n" +
			"func " + name + "() int {\n" +
			"\tvalue := 1\n" +
			"\treturn value\n" +
			"}\n\n"
	}
	return out
}
