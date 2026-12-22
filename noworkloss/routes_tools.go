// routes_tools.go names the files that copy, archive, download and in-place rewrite tools write.

package noworkloss

import (
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/wow-look-at-my/slopfix/terminal"
)

// copyWrites is where the rule's real shape shows: this is about content
// ENTERING the tree without a tool call. Bytes already in the tree have been
// through a tool call, so moving them around -- `mv old.go new.go` -- is
// ordinary refactoring. A source from outside is the splice this closes: write a
// file to /tmp with Write, then move it over the target.
//
// `cp` is NOT routed here. Copying is how a tree of files gets put in place,
// and denying it forces every such move through the Write tool per file.
func copyWrites(seg terminal.Segment, name string, p *terminal.Program, rest []terminal.Word, roots []string) []write {
	flags, operands := p.ScanArgs(rest)
	if v, ok := flags["-t"]; ok {
		if fromInsideTree(seg.Cwd, operands, roots) {
			return nil
		}
		return []write{{route: name + " -t", dir: terminal.Abs(seg.Cwd, v.Text), whole: true}}
	}
	if v, ok := flags["--target-directory"]; ok {
		if fromInsideTree(seg.Cwd, operands, roots) {
			return nil
		}
		return []write{{route: name + " --target-directory", dir: terminal.Abs(seg.Cwd, v.Text), whole: true}}
	}
	if len(operands) < 2 {
		return nil
	}
	if fromInsideTree(seg.Cwd, operands[:len(operands)-1], roots) {
		return nil
	}
	dst := operands[len(operands)-1]
	// rsync's trailing slash, several sources, or an existing directory all mean
	if len(operands) > 2 || strings.HasSuffix(dst.Text, "/") {
		return []write{{route: name, dir: terminal.Abs(seg.Cwd, dst.Text), whole: true}}
	}
	return []write{{route: name, paths: []terminal.Word{dst}, dir: seg.Cwd}}
}

// inPlaceRewrite is the rule for a program this catalog does not name. A long
// in-place flag says the program rewrites its files, whatever it is. Short
// `-i` and `-w` are ambiguous, so they count only for a program whose entry
// says inPlace.
func inPlaceRewrite(seg terminal.Segment, name string, p *terminal.Program, rest []terminal.Word) []write {
	long := terminal.WordSet("in-place-flags")
	if !slices.ContainsFunc(rest, func(a terminal.Word) bool {
		flag, _, _ := strings.Cut(a.Text, "=")
		return long.Contains(flag) || p.InPlace && (flag == "-i" || flag == "-w")
	}) {
		return nil
	}
	_, operands := p.ScanArgs(rest)
	// An unrecognised tool's operands hold its subcommand as well as its files
	var targets []terminal.Word
	for _, o := range operands {
		if looksLikePath(seg.Cwd, o) {
			targets = append(targets, o)
		}
	}
	if len(targets) == 0 {
		return nil
	}
	return []write{{route: name + " (in-place rewrite)", paths: targets, dir: seg.Cwd}}
}

// fromInsideTree reports whether every source is content the tree already holds.
// An unknowable source is not, which is what keeps `cp $SRC tracked.go` denied.
func fromInsideTree(cwd string, sources []terminal.Word, roots []string) bool {
	if len(sources) == 0 {
		return false
	}
	for _, s := range sources {
		if !s.Static || terminal.IsRemoteSpec(s.Text) {
			return false
		}
		p := terminal.Abs(cwd, s.Text)
		if p == "" {
			return false
		}
		if _, inside := insideGuarded(roots, p); !inside {
			return false
		}
	}
	return true
}

func looksLikePath(cwd string, o terminal.Word) bool {
	if !o.Static {
		return true // unknowable, and unknowable denies
	}
	// An expression is not a filename, and it carries a space.
	if strings.ContainsAny(o.Text, " \t") {
		return false
	}
	if strings.Contains(o.Text, "/") || hasFileExtension(o.Text) {
		return true
	}
	if p := terminal.Abs(cwd, o.Text); p != "" {
		if st, err := os.Stat(p); err == nil && !st.IsDir() {
			return true
		}
	}
	return false
}

func hasFileExtension(s string) bool {
	ext := filepath.Ext(s)
	if len(ext) < 2 || len(ext) > 9 {
		return false
	}
	for _, c := range ext[1:] {
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9') {
			return false
		}
	}
	return true
}

// inTreeSymlink reports a symbolic link whose target is a relative path to a
// file the same working tree guards. No edit tool can make a symlink, and its
// only content is a pointer to authored text. A target outside the tree, or in
// build output, stays a write, because it brings in text no edit tool wrote.
func inTreeSymlink(cwd string, flags map[string]terminal.Word, target, link terminal.Word, roots []string) bool {
	_, short := flags["-s"]
	_, long := flags["--symbolic"]
	if !short && !long || !target.Static || !link.Static || filepath.IsAbs(target.Text) {
		return false
	}
	linkPath := terminal.Abs(cwd, link.Text)
	if linkPath == "" {
		return false
	}
	if st, err := os.Stat(linkPath); err == nil && st.IsDir() {
		linkPath = filepath.Join(linkPath, filepath.Base(target.Text))
	}
	targetPath := filepath.Join(filepath.Dir(linkPath), target.Text)
	linkRoot, linkIn := insideGuarded(roots, linkPath)
	targetRoot, targetIn := insideGuarded(roots, targetPath)
	if !linkIn || !targetIn || linkRoot != targetRoot {
		return false
	}
	// A target that is itself a link must also end in the tree.
	if st, err := os.Lstat(targetPath); err == nil && st.Mode()&os.ModeSymlink != 0 {
		real, err := filepath.EvalSymlinks(targetPath)
		realRoot, rootErr := filepath.EvalSymlinks(linkRoot)
		if err != nil || rootErr != nil {
			return false
		}
		rel, err := filepath.Rel(realRoot, real)
		return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
	}
	return true
}

