// noFlags is scanArgs' "this command has no value-taking flags" argument.

package noworkloss

import (
	"path/filepath"
	"strings"

	"github.com/wow-look-at-my/go-containers/set"
	"mvdan.cc/sh/v3/syntax"
	"github.com/wow-look-at-my/slopfix/terminal"
)

// noFlags is scanArgs' "this command has no value-taking flags" argument.
var noFlags = set.Of[string]()

// A write is a file mutation a segment would perform.
type write struct {
	route string // how the message names the command
	paths []terminal.Word // named targets, resolved against dir
	dir   string // where the write lands when paths is empty
	whole bool   // the write lands somewhere under dir rather than at a named path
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

	if allowedFormatter(name, rest) {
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

func redirectWrites(seg terminal.Segment) []write {
	var out []write
	for _, r := range seg.Redirs {
		if !writesFile(r) || isDeviceFile(r.File.Text) {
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

func isDeviceFile(p string) bool {
	return p == "/dev/null" || p == "/dev/stdout" || p == "/dev/stderr" ||
		p == "/dev/tty" || strings.HasPrefix(p, "/dev/fd/")
}

// fileWrites is the catalog of programs that mutate a file named on their own
// argv. Each entry resolves the target rather than matching the program name and
// stopping there, so the denial can say which path it stopped.
func fileWrites(seg terminal.Segment, name string, rest []terminal.Word, roots []string) []write {
	one := func(route string, paths ...terminal.Word) []write {
		return []write{{route: route, paths: paths, dir: seg.Cwd}}
	}
	under := func(route, dir string) []write {
		return []write{{route: route, dir: dir, whole: true}}
	}

	switch name {
	case "sed":
		return nil
	case "awk", "gawk", "mawk", "nawk":
		return awkWrites(seg, rest)

	case "tee":
		_, operands := scanArgs(rest, noFlags)
		if len(operands) == 0 {
			return nil
		}
		return one("tee", operands...)

	case "sponge":
		_, operands := scanArgs(rest, noFlags)
		return one("sponge", operands...)

	case "dd":
		for _, a := range rest {
			if v, ok := strings.CutPrefix(a.Text, "of="); ok {
				return one("dd of=", terminal.Word{Text: v, Static: a.Static})
			}
		}

	case "truncate":
		flags, operands := scanArgs(rest, set.Of[string]("-s", "--size", "-r", "--reference"))
		if _, ok := flags["-s"]; !ok {
			if _, ok := flags["--size"]; !ok {
				return nil
			}
		}
		return one("truncate", operands...)

	case "mv", "install", "rsync", "scp":
		return copyWrites(seg, name, rest, roots)

	case "ln":
		// A symlink replaces the path it is created at, so the link is written.
		flags, operands := scanArgs(rest, set.Of[string]("-t", "--target-directory"))
		if v, ok := flags["-t"]; ok {
			return under("ln -t", terminal.Abs(seg.Cwd, v.Text))
		}
		if v, ok := flags["--target-directory"]; ok {
			return under("ln --target-directory", terminal.Abs(seg.Cwd, v.Text))
		}
		switch len(operands) {
		case 0:
			return nil
		case 1:
			return one("ln", terminal.Word{Text: filepath.Base(operands[0].Text), Static: operands[0].Static})
		case 2:
			if inTreeSymlink(seg.Cwd, flags, operands[0], operands[1], roots) {
				return nil
			}
			return one("ln", operands[1])
		default:
			return under("ln", terminal.Abs(seg.Cwd, operands[len(operands)-1].Text))
		}

	case "patch":
		// The files a patch touches are named inside the patch, not on the argv,
		flags, _ := scanArgs(rest, set.Of[string]("-o", "--output", "-d", "--directory", "-i", "--input", "-p", "--strip", "-B", "-D", "-r", "-z"))
		if v, ok := flags["-o"]; ok {
			return one("patch -o", v)
		}
		if v, ok := flags["--output"]; ok {
			return one("patch --output", v)
		}
		dir := seg.Cwd
		if v, ok := flags["-d"]; ok {
			dir = terminal.Abs(seg.Cwd, v.Text)
		} else if v, ok := flags["--directory"]; ok {
			dir = terminal.Abs(seg.Cwd, v.Text)
		}
		return under("patch", dir)

	case "tar":
		return tarWrites(seg, rest)

	case "unzip":
		flags, _ := scanArgs(rest, set.Of[string]("-d", "-x"))
		dir := seg.Cwd
		if v, ok := flags["-d"]; ok {
			dir = terminal.Abs(seg.Cwd, v.Text)
		}
		return under("unzip", dir)

	case "xxd":
		flags, operands := scanArgs(rest, set.Of[string]("-c", "-g", "-l", "-o", "-s"))
		if _, ok := flags["-r"]; !ok {
			if _, ok := flags["--revert"]; !ok {
				return nil
			}
		}
		if len(operands) >= 2 {
			return one("xxd -r", operands[1])
		}

	case "base64", "openssl":
		flags, _ := scanArgs(rest, set.Of[string]("-o", "--output", "-out"))
		for _, f := range []string{"-o", "--output", "-out"} {
			if v, ok := flags[f]; ok && v.Text != "" {
				return one(name+" "+f, v)
			}
		}

	case "curl":
		return curlWrites(seg, rest)

	case "wget":
		flags, _ := scanArgs(rest, set.Of[string]("-O", "--output-document", "-P", "--directory-prefix"))
		if v, ok := flags["-O"]; ok {
			return one("wget -O", v)
		}
		if v, ok := flags["--output-document"]; ok {
			return one("wget -O", v)
		}
		dir := seg.Cwd
		if v, ok := flags["-P"]; ok {
			dir = terminal.Abs(seg.Cwd, v.Text)
		} else if v, ok := flags["--directory-prefix"]; ok {
			dir = terminal.Abs(seg.Cwd, v.Text)
		}
		return under("wget", dir)

	case "gh":
		return ghWrites(seg, rest)
	}

	if w, ok := auditedWrites(seg, name, rest); ok {
		return w
	}
	return inPlaceRewrite(seg, name, rest)
}
