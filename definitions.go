// definitions.go finds the functions and classes a copied source file can lose.

package slopfix

import (
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/wow-look-at-my/go-containers/set"
	ts "github.com/wow-look-at-my/go-tree-sitter"
	"github.com/wow-look-at-my/slopfix/code"
	"github.com/wow-look-at-my/slopfix/commentfix"
)

// definition is a top-level function or class, with the comment run above it.
type definition struct {
	name string
	DuplicateBlock
}

// definitionTypes are the nodes a grammar gives a function or a class.
var definitionTypes = set.Of(
	"function_definition", "function_declaration", "generator_function_declaration", "function_item", "method_declaration",
	"class_declaration", "abstract_class_declaration", "class_specifier", "struct_specifier",
)

// nameTypes are the nodes that spell the name of a definition.
var nameTypes = set.Of("identifier", "type_identifier", "word")

// calledByRuntime matches a function the runtime or a test runner calls.
var calledByRuntime = regexp.MustCompile(`^(?:main|wmain|WinMain|DllMain|init|mainImage|_start|(?:Test|Benchmark|Fuzz|Example).*)$`)

// identifiers matches each name in the text of any language a grammar reads.
var identifiers = regexp.MustCompile(`[A-Za-z_$][\w$]*`)

// definitions answers the functions and classes at the top level of a source
// file that a cut can take whole. Definitions also answers how many the file
// holds in all. A file its grammar rejects holds none.
func definitions(filename string, lines []string) (out []definition, total int) {
	src := strings.Join(lines, "\n")
	root, ok := code.Parse(filename, src)
	if !ok {
		return nil, 0
	}
	kids := code.NamedChildren(root)
	for i, node := range kids {
		inner := node
		if node.Type() == "export_statement" {
			inner = node.ChildByFieldName("declaration")
		}
		if inner.IsNull() || !definitionTypes.Contains(inner.Type()) {
			continue
		}
		total++
		start, end := int(node.StartPoint().Row), int(node.EndPoint().Row)
		// A line that also holds other code cannot go.
		if i > 0 && int(kids[i-1].EndPoint().Row) >= start && kids[i-1].EndPoint().Column > 0 {
			continue
		}
		if i+1 < len(kids) && int(kids[i+1].StartPoint().Row) <= end {
			continue
		}
		name := nameOf(inner, src)
		// An interface calls a method by no name a search finds.
		if name == "" || inner.Type() == "method_declaration" || calledByRuntime.MatchString(name) {
			continue
		}
		block := DuplicateBlock{Start: commentStart(lines, start) + 1, End: end + 1}
		if hasDirective(lines[block.Start-1 : block.End]) {
			continue
		}
		out = append(out, definition{name, block})
	}
	return out, total
}

// nameOf answers the name a definition declares. A C declarator nests, so the
// walk follows it down. An operator and a qualified name answer nothing.
func nameOf(node ts.Node, src string) string {
	name := node.ChildByFieldName("name")
	for name.IsNull() {
		node = node.ChildByFieldName("declarator")
		if node.IsNull() {
			return ""
		}
		if name = node; !nameTypes.Contains(node.Type()) {
			name = node.ChildByFieldName("name")
		}
	}
	if !nameTypes.Contains(name.Type()) {
		return ""
	}
	return src[name.StartByte():name.EndByte()]
}

// hasDirective reports a block that a compiler or a linker reaches through an
// attribute or a directive, not by its name.
func hasDirective(lines []string) bool {
	for _, line := range lines {
		line = strings.TrimSpace(line)
		preprocessed := strings.HasPrefix(line, "#") && line != "#" && !strings.HasPrefix(line, "# ")
		if preprocessed || strings.HasPrefix(line, "//go:") || strings.HasPrefix(line, "//export ") || strings.HasPrefix(line, "[[") ||
			strings.Contains(line, "__attribute__") || strings.Contains(line, "__declspec") {
			return true
		}
	}
	return false
}

// sharedDefinitions answers the definitions of the later copy whose every line
// the earlier copy holds.
func sharedDefinitions(p duplicatePair) []definition {
	have := lineCounts(p.from)
	all, _ := definitions(p.b, p.lines)
	var out []definition
	for _, d := range all {
		if blockShared(have, p.lines, d.DuplicateBlock) {
			out = append(out, d)
		}
	}
	return out
}

// usedNames answers which of the names some file under root uses without a
// definition of its own. With no names, it does not read the tree.
func usedNames(root string, names set.Set[string]) (map[string][]string, error) {
	used := map[string][]string{}
	if names.Len() == 0 {
		return used, nil
	}
	for _, file := range commentfix.TreeFilesMatching(root, func(string) bool { return true }) {
		if info, err := os.Lstat(file); err != nil || !info.Mode().IsRegular() {
			continue
		}
		content, err := os.ReadFile(file)
		if err != nil {
			return used, err
		}
		found := set.New[string]()
		for _, name := range identifiers.FindAllString(string(content), -1) {
			if names.Contains(name) {
				found.Add(name)
			}
		}
		if found.Len() == 0 {
			continue
		}
		own := set.New[string]()
		defined, _ := definitions(file, strings.Split(string(content), "\n"))
		for _, d := range defined {
			own.Add(d.name)
		}
		for name := range found.All() {
			if !own.Contains(name) {
				used[name] = append(used[name], filepath.Dir(file))
			}
		}
	}
	return used, nil
}

// unusedDefinitions answers the shared definitions the later copy can lose. A
// definition stays when another file uses its name, or when the rest of the copy
// does. The last definition of a file stays too, so no copy ends with no code.
func unusedDefinitions(p duplicatePair, used map[string][]string) []DuplicateBlock {
	// A file beside the earlier copy uses that copy.
	elsewhere := func(dir string) bool { return dir != filepath.Dir(p.a) }
	var cut []definition
	for _, d := range p.shared {
		if !slices.ContainsFunc(used[d.name], elsewhere) && !usesImport(p, d) {
			cut = append(cut, d)
		}
	}
	if _, total := definitions(p.b, p.lines); len(cut) > 0 && len(cut) == total {
		cut = cut[:len(cut)-1]
	}
	// A definition that stays can use one the cut takes, so the check runs until none does.
	for {
		kept := set.Of(identifiers.FindAllString(remainder(p.lines, cut), -1)...)
		var next []definition
		for _, d := range cut {
			if !kept.Contains(d.name) {
				next = append(next, d)
			}
		}
		if len(next) == len(cut) {
			break
		}
		cut = next
	}
	var out []DuplicateBlock
	for _, d := range cut {
		out = append(out, d.DuplicateBlock)
	}
	return out
}

// remainder answers the text a cut leaves.
func remainder(lines []string, cut []definition) string {
	gone := make([]bool, len(lines))
	for _, d := range cut {
		for i := d.Start - 1; i < d.End; i++ {
			gone[i] = true
		}
	}
	var out []string
	for i, line := range lines {
		if !gone[i] {
			out = append(out, line)
		}
	}
	return strings.Join(out, "\n")
}

// goImport matches an import of a Go file, alone or in a group.
var goImport = regexp.MustCompile(`^(?:import\s+)?(?:(\w+)\s+)?"([^"]+)"$`)

// usesImport reports a Go definition that names an import of its file. Its cut can
// leave the import with no user, and Go refuses to compile that.
func usesImport(p duplicatePair, d definition) bool {
	if filepath.Ext(p.b) != ".go" {
		return false
	}
	body := strings.Join(p.lines[d.Start-1:d.End], "\n")
	for _, line := range p.lines {
		m := goImport.FindStringSubmatch(strings.TrimSpace(line))
		if m == nil {
			continue
		}
		name := m[1]
		if name == "" {
			name = path.Base(m[2])
		}
		if strings.Contains(body, name+".") {
			return true
		}
	}
	return false
}
