package slopfix_test

import _ "embed"

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/wow-look-at-my/slopfix"
	"github.com/wow-look-at-my/slopfix/commentfix"
)

// tree writes each named file under a single root and answers it.
func tree(t *testing.T, files map[string]string) string {
	t.Helper()
	root := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(root, "go.mod"), []byte("module x\n\ngo 1.25\n"), 0o600))
	for name, content := range files {
		path := filepath.Join(root, name)
		require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o755))
		require.NoError(t, os.WriteFile(path, []byte(content), 0o600))
	}
	return root
}

func read(t *testing.T, path string) string {
	t.Helper()
	content, err := os.ReadFile(path)
	require.NoError(t, err)
	return string(content)
}

// The comment sweep reached a single rule family. A build calling this repairs
// a workflow and a document in the same pass, which is the whole point.
func TestFixTreeRepairsEveryRuleFamily(t *testing.T) {
	root := tree(t, map[string]string{
		".github/workflows/ci.yml": testFixTreeRepairsEveryRuleFamilyYml,
		"notes.md":                 "It has three plugins.\n",
	})

	out := slopfix.FixTree(root)

	assert.Contains(t, read(t, filepath.Join(root, ".github/workflows/ci.yml")), "# one two")
	assert.Contains(t, read(t, filepath.Join(root, "notes.md")), "It has plugins.")
	assert.Len(t, out.Repaired, 2)
}

// A file no rule reads is not opened, so a tree of them costs no repair.
func TestFixTreeLeavesAFileNoRuleReads(t *testing.T) {
	root := tree(t, map[string]string{"data.bin": "\x00\x01\x02"})

	out := slopfix.FixTree(root)

	assert.Empty(t, out.Repaired)
	assert.Equal(t, "\x00\x01\x02", read(t, filepath.Join(root, "data.bin")))
}

// A clean tree is rewritten nowhere, which is what makes the sweep safe to run
// on every build.
func TestFixTreeWritesNothingWhenThereIsNothingToRepair(t *testing.T) {
	root := tree(t, map[string]string{".github/workflows/ci.yml": testFixTreeWritesNothingWhenThereIsNothingToRepairYml})
	path := filepath.Join(root, ".github/workflows/ci.yml")
	before, err := os.Stat(path)
	require.NoError(t, err)

	out := slopfix.FixTree(root)

	assert.Empty(t, out.Repaired)
	after, err := os.Stat(path)
	require.NoError(t, err)
	assert.Equal(t, before.ModTime(), after.ModTime(), "a clean file was rewritten")
}

// Consider a number in a comment. That number is repaired, the code beside it
// stays, and the rename leaves no scratch file behind for the next walk to
// read.
func TestFixTreeRepairsANumberInAComment(t *testing.T) {
	root := tree(t, map[string]string{
		"main.go": "// Command main reserves slots.\npackage main\n\n// It reserves 4 slots and one lock.\nfunc main() {}\n",
	})

	out := slopfix.FixTree(root)

	assert.Contains(t, out.Repaired, filepath.Join(root, "main.go"))
	src := read(t, filepath.Join(root, "main.go"))
	assert.Contains(t, src, "func main() {}")
	assert.NotContains(t, src, "4 slots")
	assert.Empty(t, commentfix.CheckTree(root).Findings)
	entries, err := os.ReadDir(root)
	require.NoError(t, err)
	for _, entry := range entries {
		assert.NotContains(t, entry.Name(), "slopfix")
	}
}

func TestFixTreeQuotesWhatItRemoved(t *testing.T) {
	root := tree(t, map[string]string{"notes.md": "It has three plugins.\n"})

	out := slopfix.FixTree(root)

	require.NotEmpty(t, out.Repaired)
	assert.Equal(t, root+"/notes.md", out.Repaired[0])
}

func TestReadsAnswersTheFilesEveryRuleCovers(t *testing.T) {
	assert.True(t, slopfix.Reads("notes.md"))
	assert.True(t, slopfix.Reads(".github/workflows/ci.yml"))
	assert.True(t, slopfix.Reads("main.go"))
	assert.False(t, slopfix.Reads("data.bin"))
}

//go:embed testdata/test-fix-tree-repairs-every-rule-family.yml
var testFixTreeRepairsEveryRuleFamilyYml string

//go:embed testdata/test-fix-tree-writes-nothing-when-there-is-nothing-to-repair.yml
var testFixTreeWritesNothingWhenThereIsNothingToRepairYml string
