// routes.go names every write a command performs.

package noworkloss

import (
	"path/filepath"

	"github.com/wow-look-at-my/slopfix/terminal"
	"mvdan.cc/sh/v3/syntax"
)


// A write is a file mutation a segment would perform.
type write struct {
	route string          // how the message names the command
	paths []terminal.Word // named targets, resolved against dir
	dir   string          // where the write lands when paths is empty
	whole bool            // the write lands somewhere under dir rather than at a named path
	// opaque carries the reason a route's targets cannot be resolved, and denies.
	opaque string
	// fromScript marks a write read out of a script FILE. classify stamps it,
	fromScript bool
}

// classify returns every write a segment performs. What it closes is every
// route where the command text itself performs or directs the write.
func classify(seg terminal.Segment, roots []string, aliases *aliasResolver, depth int) []write {
	return stampScriptWrites(classifyRoutes(seg, roots, aliases, depth), seg.FromScript)
}

// stampScriptWrites records where a write came from, in a single place, so a route
// added later inherits the answer instead of forgetting it.
func stampScriptWrites(out []write, fromScript bool) []write {
	if !fromScript {
		return out
	}
	for i := range out {
		out[i].fromScript = true
	}
	return out
}

func classifyRoutes(seg terminal.Segment, roots []string, aliases *aliasResolver, depth int) []write {
	out := redirectWrites(seg)
	if len(seg.Argv) == 0 {
		return out
	}
	name := terminal.CommandName(seg.Argv[0].Text)
	rest := seg.Argv[1:]

	// A formatter writes only a canonical reformat, which separates it from
	// `sed -i`.
	if p, _ := terminal.ProgramNamed(stripVersion(name)); p.FormatsOnly(rest) {
		return out
	}
	if w, ok := gitWrites(seg, name, rest); ok {
		if len(w) > 0 {
			return append(out, w...)
		}
		// A verb with no write route of its own may still be an alias for a
		// write, so provenance sees through the same aliases.
		for _, expanded := range aliases.expand(seg, depth) {
			out = append(out, classify(expanded, roots, aliases, depth+1)...)
		}
		return out
	}
	if w, ok := remoteWrites(seg, name, rest); ok {
		return append(out, w...)
	}
	if w, ok := interpreterWrites(seg, name, rest, roots); ok {
		return append(out, w...)
	}
	return append(out, fileWrites(seg, name, rest, roots)...)
}

// fileWrites is every file the command names on its own arguments. The entry
// of the program in programs.xml says where they stand.
func fileWrites(seg terminal.Segment, name string, rest []terminal.Word, roots []string) []write {
	p, _ := terminal.ProgramNamed(name)
	switch {
	case p.WritesNothing:
		return nil
	case p.Kind == terminal.KindAwk:
		return awkWrites(seg, p, rest)
	case p.Kind == terminal.KindCopy:
		return copyWrites(seg, name, p, rest, roots)
	case p.Kind == terminal.KindLink:
		return linkWrites(seg, name, p, rest, roots)
	case len(p.Writes) == 0:
		return inPlaceRewrite(seg, name, p, rest)
	}
	var out []write
	for _, w := range p.FileWrites(name, rest, seg.Cwd) {
		out = append(out, write{route: w.Route, paths: w.Paths, dir: w.Dir, whole: w.Whole})
	}
	return out
}

// linkWrites names the link. A symlink replaces the path it is created at.
func linkWrites(seg terminal.Segment, name string, p *terminal.Program, rest []terminal.Word, roots []string) []write {
	flags, operands := p.ScanArgs(rest)
	under := func(route, dir string) []write {
		return []write{{route: route, dir: terminal.Abs(seg.Cwd, dir), whole: true}}
	}
	for _, f := range []string{"-t", "--target-directory"} {
		if v, ok := flags[f]; ok {
			return under(name+" "+f, v.Text)
		}
	}
	switch len(operands) {
	case 0:
		return nil
	case 1:
		link := terminal.Word{Text: filepath.Base(operands[0].Text), Static: operands[0].Static}
		return []write{{route: name, paths: []terminal.Word{link}, dir: seg.Cwd}}
	case 2:
		if inTreeSymlink(seg.Cwd, flags, operands[0], operands[1], roots) {
			return nil
		}
		return []write{{route: name, paths: operands[1:], dir: seg.Cwd}}
	}
	return under(name, operands[len(operands)-1].Text)
}

func redirectWrites(seg terminal.Segment) []write {
	var out []write
	for _, r := range seg.Redirs {
		if !writesFile(r) || terminal.IsDevice(r.File.Text) {
			continue
		}
		op := ">"
		if r.Op == syntax.AppOut || r.Op == syntax.AppAll {
			op = ">>"
		}
		// Every descriptor counts: a file the tree holds is authored content
		out = append(out, write{route: terminal.RedirLabel(r, op), paths: []terminal.Word{r.File}, dir: seg.Cwd})
	}
	return out
}

func writesFile(r terminal.RedirTarget) bool {
	switch r.Op {
	case syntax.RdrOut, syntax.AppOut, syntax.ClbOut, syntax.RdrAll, syntax.AppAll, syntax.RdrInOut:
		return true
	case syntax.DplOut:
		// A digit target duplicates a descriptor; `>&file` opens a file.
		t := r.File.Text
		if t == "-" {
			return false
		}
		for _, c := range t {
			if c < '0' || c > '9' {
				return true
			}
		}
	}
	return false
}
