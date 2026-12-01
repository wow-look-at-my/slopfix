// sweep.go is the whole-tree face of the rule. It knows which files carry
// prose a rule reads, and which directories hold text nobody here authored.
// It also writes a repaired file back. A caller names the root and reads the result.
//
// The walk lives here rather than in each caller. A caller that owns its own
// walk owns its own skip list too, and skip lists drift. Any of them ends up
// rewriting a vendored tree or a submodule. This belongs to somebody else.
package commentfix

import (
	"os"
	"path/filepath"
	"strings"

	"github.com/wow-look-at-my/go-containers/set"
	"github.com/wow-look-at-my/slopfix/gitmod"
	"github.com/wow-look-at-my/slopfix/trace"
	"github.com/wow-look-at-my/slopfix/walktree"
)

// skipDirs hold text nobody in the tree authored.
var skipDirs = set.Of("vendor", "node_modules", "testdata", "build", "dist")

// MaxFileBytes is where a file stops being prose and becomes a blob.
const MaxFileBytes = 1 << 20

// TreeResult is what a whole-tree check found.
type TreeResult struct {
	// Read is how many files the walk opened.
	Read int
	// Findings carry each number in a comment, one per line.
	Findings []Finding
}

// Removal is a piece of prose the repair deleted.
type Removal struct {
	Path string
	Text string
}

// Finding is a number in a comment.
type Finding struct {
	Path   string
	Line   int
	Col    int
	Number string
}

// CheckTree reads every file of the walk and writes none. The repair of a tree
// is slopfix.FixTree, which runs every rule.
func CheckTree(root string) TreeResult {
	var out TreeResult
	for _, path := range TreeFiles(root) {
		src, err := os.ReadFile(path)
		if err != nil {
			continue
		}
		out.Read++
		out.Findings = append(out.Findings, findings(path, string(src))...)
	}
	return out
}

// findings keeps a finding per line rather than per number, because the repair
// is a rewrite of the line whatever it counts.
func findings(path, src string) []Finding {
	seen := set.New[int]()
	var out []Finding
	for _, hit := range Check(path, src) {
		if seen.Contains(hit.Line) {
			continue
		}
		seen.Add(hit.Line)
		out = append(out, Finding{Path: path, Line: hit.Line, Col: hit.Col, Number: hit.Number})
	}
	return out
}

// WriteFile replaces path with text through a rename. A run killed part way
// leaves the file whole: either as it was or as the repair wrote it.
// A symlink keeps its link: the write goes to the file the link names.
func WriteFile(path, text string) error {
	if target, err := filepath.EvalSymlinks(path); err == nil {
		path = target
	}
	info, err := os.Stat(path)
	mode := os.FileMode(0o644)
	if err == nil {
		mode = info.Mode().Perm()
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+".slopfix")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.WriteString(text); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Chmod(tmp.Name(), mode); err != nil {
		return err
	}
	if err := os.Rename(tmp.Name(), path); err != nil {
		return err
	}
	walktree.Created(path)
	return nil
}

// TreeFiles returns every file under root whose comments this rule reads.
func TreeFiles(root string) []string {
	return TreeFilesMatching(root, Supported)
}

// TreeFilesMatching is TreeFiles for a caller whose rule reads a different set
// of files. The walk, and so the skip list, stays what this package owns.
func TreeFilesMatching(root string, reads func(string) bool) []string {
	defer trace.Phase("commentfix/walk")()
	// Where the root is not a module, the modules below it are the whole tree.
	_, err := os.Stat(filepath.Join(root, "go.mod"))
	rootIsModule := err == nil
	// A gitlink stays a submodule when nobody ran init and a build copied files into it.
	gitlinks, _ := gitmod.Skip(root)
	var out []string
	enter := func(dir string) bool {
		return !skipDir(root, dir, filepath.Base(dir), rootIsModule) && !gitlinks.Contains(gitmod.Resolved(dir))
	}
	walktree.Get(root).Visit(enter, func(path string, _ walktree.Entry) {
		if !reads(path) {
			return
		}
		if info, err := os.Lstat(path); err == nil && info.Size() > MaxFileBytes {
			return
		}
		out = append(out, path)
	})
	return withoutVendored(root, withoutIgnored(root, out))
}

// skipDir reports whether the walk stops here. A nested module's prose belongs
// to that module, and a submodule's to another repository: no fix here lands in
// either of them.
func skipDir(root, path, name string, rootIsModule bool) bool {
	if path == root {
		return false
	}
	if name == ".github" {
		// The workflows the gate reads live under a dotted directory, so the rule.
		return false
	}
	if strings.HasPrefix(name, ".") || skipDirs.Contains(name) {
		return true
	}
	if IsSubmodule(path) || isNestedClone(path) {
		return true
	}
	return rootIsModule && isNestedModule(path)
}

// isNestedClone reports whether dir holds a repository of its own, as a second
// checkout in a CI workspace does. Its prose belongs to that repository.
func isNestedClone(dir string) bool {
	head, headErr := os.Stat(filepath.Join(dir, ".git", "HEAD"))
	objects, objectsErr := os.Stat(filepath.Join(dir, ".git", "objects"))
	return headErr == nil && head.Mode().IsRegular() && objectsErr == nil && objects.IsDir()
}

// IsSubmodule reports whether dir is a git submodule's working tree. Git marks
// such a tree by writing .git as a FILE holding a gitdir pointer.
func IsSubmodule(dir string) bool {
	info, err := os.Stat(filepath.Join(dir, ".git"))
	return err == nil && info.Mode().IsRegular()
}

// isNestedModule reports whether dir declares a module of its own.
func isNestedModule(dir string) bool {
	_, err := os.Stat(filepath.Join(dir, "go.mod"))
	return err == nil
}
