package slopfix_test

import _ "embed"

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/wow-look-at-my/slopfix"
)

// gitRepo builds a real repository and stages every file, because the binary
// rule reads what git tracks and the copy rule reads gitattributes.
func gitRepo(t *testing.T, files map[string]string) string {
	t.Helper()
	root := t.TempDir()
	for name, content := range files {
		path := filepath.Join(root, filepath.FromSlash(name))
		require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o755))
		require.NoError(t, os.WriteFile(path, []byte(content), 0o644))
	}
	for _, args := range [][]string{{"init", "-q"}, {"add", "-A"}} {
		cmd := exec.Command("git", args...)
		cmd.Dir = root
		out, err := cmd.CombinedOutput()
		require.NoError(t, err, string(out))
	}
	return root
}

// checkOnly runs the repository rule a test is about.
func checkOnly(root, id string) []slopfix.TreeFinding {
	return slopfix.CheckTreeWith(root, slopfix.Request{Rules: []slopfix.Rule{slopfix.RuleRepo}, IDs: []string{id}}).Findings
}

func pathsOf(findings []slopfix.TreeFinding) []string {
	var out []string
	for _, f := range findings {
		out = append(out, filepath.ToSlash(f.Path)+" "+f.ID)
	}
	return out
}

const elf = "\x7fELF\x02\x01\x01\x00rest of the binary"

func TestATrackedExecutableIsReportedAndFixDeletesIt(t *testing.T) {
	root := gitRepo(t, map[string]string{"bin/tool": elf, "main.go": "package main\n", "app.exe": "MZ\x90\x00"})
	assert.ElementsMatch(t, []string{"app.exe repo/binary", "bin/tool repo/binary"}, pathsOf(checkOnly(root, slopfix.IDBinary)))

	slopfix.FixTreeWith(root, slopfix.Request{Rules: []slopfix.Rule{slopfix.RuleRepo}, IDs: []string{slopfix.IDBinary}})
	assert.NoFileExists(t, filepath.Join(root, "bin", "tool"))
	assert.NoFileExists(t, filepath.Join(root, "app.exe"))
	assert.FileExists(t, filepath.Join(root, "main.go"))
	assert.Empty(t, checkOnly(root, slopfix.IDBinary))
}

// Git LFS stores a pointer in the index and writes the binary into the
// checkout. Git itself holds no executable, so fix must keep the file.
func TestAGitLFSExecutableIsKept(t *testing.T) {
	pointer := "version https://git-lfs.github.com/spec/v1\noid sha256:4d7a214614ab2935c943f9e0ff69d22eadbb8f32b1258daaa5e2ca24d17e2393\nsize 31\n"
	root := gitRepo(t, map[string]string{
		".gitattributes":      "bin/tool filter=lfs diff=lfs merge=lfs -text\n",
		"bin/tool":            pointer,
		"testdata/fixture.so": elf,
	})
	require.NoError(t, os.WriteFile(filepath.Join(root, "bin", "tool"), []byte(elf), 0o755))
	assert.Equal(t, []string{"testdata/fixture.so repo/binary"}, pathsOf(checkOnly(root, slopfix.IDBinary)))

	slopfix.FixTreeWith(root, slopfix.Request{Rules: []slopfix.Rule{slopfix.RuleRepo}, IDs: []string{slopfix.IDBinary}})
	assert.FileExists(t, filepath.Join(root, "bin", "tool"))
	assert.NoFileExists(t, filepath.Join(root, "testdata", "fixture.so"))
}

func TestAnUntrackedExecutableIsNotTheRepositorys(t *testing.T) {
	root := gitRepo(t, map[string]string{".gitignore": "build/\n"})
	require.NoError(t, os.MkdirAll(filepath.Join(root, "build"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(root, "build", "tool"), []byte(elf), 0o755))
	assert.Empty(t, checkOnly(root, slopfix.IDBinary))
}

// A CI container checks the tree out as another user. A bare git refuses that
// tree, and a disk walk then reads every ignored build output.
func TestABuildOutputInATreeAnotherUserOwnsIsNotReported(t *testing.T) {
	root := gitRepo(t, map[string]string{".gitignore": "build/\n"})
	require.NoError(t, os.MkdirAll(filepath.Join(root, "build"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(root, "build", "tool"), []byte(elf), 0o755))
	t.Setenv("GIT_TEST_ASSUME_DIFFERENT_OWNER", "1")
	// A runner's own config can trust every directory, which hides the refusal.
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	refused, err := exec.Command("git", "-C", root, "ls-files").CombinedOutput()
	require.Error(t, err, "the fixture must make a bare git refuse the tree")
	require.Contains(t, string(refused), "dubious ownership")
	assert.Empty(t, checkOnly(root, slopfix.IDBinary))
}

func TestATreeGitCannotListIsReadFromDisk(t *testing.T) {
	root := gitRoot(t, map[string]string{"tool": elf})
	assert.Equal(t, []string{"tool repo/binary"}, pathsOf(checkOnly(root, slopfix.IDBinary)))
}

// script is long enough that a single added comment line keeps it over the share.
var script = func() string {
	lines := []string{"import { run } from './run';"}
	for _, step := range []string{"read", "parse", "check", "build", "write", "send", "log", "close", "sync", "wait"} {
		lines = append(lines, "export function "+step+"(n: number) {", "  return run('"+step+"', n);", "}")
	}
	return strings.Join(lines, "\n") + "\n"
}()

func TestTwoFilesOfOneNameThatMatchAreReported(t *testing.T) {
	root := gitRepo(t, map[string]string{
		"a/run.ts":   script,
		"b/run.ts":   "// The copy differs in a comment alone.\n" + script,
		"c/run.ts":   "export const other = true;\n",
		"d/other.ts": script,
	})
	findings := checkOnly(root, slopfix.IDNearDuplicate)
	require.Len(t, findings, 1)
	assert.Equal(t, "b/run.ts", filepath.ToSlash(findings[0].Path))
	assert.Contains(t, findings[0].Rule, "a/run.ts")
}

// Each copy is reported once, so the report grows with the copies and not with the pairs.
func TestEachCopyIsReportedOnce(t *testing.T) {
	root := gitRepo(t, map[string]string{"a/run.ts": script, "b/run.ts": script, "c/run.ts": script})
	assert.Equal(t, []string{"b/run.ts repo/near-duplicate", "c/run.ts repo/near-duplicate"}, pathsOf(checkOnly(root, slopfix.IDNearDuplicate)))
}

// No attribute exempts a copy. The only answer to a copy is one file.
func TestNoAttributeExemptsACopy(t *testing.T) {
	root := gitRepo(t, map[string]string{
		".gitattributes":  "copies/** slopfix-copy\n",
		"copies/a/run.ts": script,
		"copies/b/run.ts": script,
	})
	assert.Equal(t, []string{"copies/b/run.ts repo/near-duplicate"}, pathsOf(checkOnly(root, slopfix.IDNearDuplicate)))
}

// A symlink is the file it names, so it is the answer to a copy and never a copy itself.
func TestASymlinkIsNotACopy(t *testing.T) {
	root := gitRepo(t, map[string]string{"a/run.ts": script, "b/.keep": ""})
	require.NoError(t, os.Symlink("../a/run.ts", filepath.Join(root, "b", "run.ts")))
	cmd := exec.Command("git", "add", "-A")
	cmd.Dir = root
	out, err := cmd.CombinedOutput()
	require.NoError(t, err, string(out))
	assert.Empty(t, checkOnly(root, slopfix.IDNearDuplicate))
}

func TestFilesEachDirectoryNeedsAreNotCopies(t *testing.T) {
	manifest := testFilesEachDirectoryNeedsAreNotCopiesJson
	root := gitRepo(t, map[string]string{"a/package.json": manifest, "b/package.json": manifest, "a/.keep": "", "b/.keep": ""})
	assert.Empty(t, checkOnly(root, slopfix.IDNearDuplicate))
}

// ts0, pnpm and each read the file in the directory they build. The
// repository-scripts repair writes a justfile beside each manifest.
func TestBuildToolFilesInEachActionAreNotCopies(t *testing.T) {
	ts0 := testBuildToolFilesInEachActionAreNotCopiesJson
	workspace := "allowBuilds:\n  esbuild: true\n"
	recipes := "[private]\nhelp:\n\t@just --list\n\nbuild:\n\tpnpm install\n\tts0 build\n"
	files := map[string]string{}
	for _, dir := range []string{"cache-cleanup", "cache-upload"} {
		files[dir+"/ts0.json"] = ts0
		files[dir+"/pnpm-workspace.yaml"] = workspace
		files[dir+"/justfile"] = recipes
	}
	assert.Empty(t, checkOnly(gitRepo(t, files), slopfix.IDNearDuplicate))
}

// nearDuplicateOnly selects the rule for copies and no other.
var nearDuplicateOnly = slopfix.Request{Rules: []slopfix.Rule{slopfix.RuleRepo}, IDs: []string{slopfix.IDNearDuplicate}}

// fixedFiles repairs root and answers what each named file then holds.
func fixedFiles(t *testing.T, root string, req slopfix.Request, files map[string]string) map[string]string {
	t.Helper()
	slopfix.FixTreeWith(root, req)
	out := map[string]string{}
	for name := range files {
		got, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(name)))
		require.NoError(t, err)
		out[name] = string(got)
	}
	return out
}

// A repository of compiler tests repeats these files in each test directory. A
// test driver or a compiler reads every one, so a cut from any of them breaks it.
func TestCopiesOfCodeAndDataStayAsWritten(t *testing.T) {
	files := map[string]string{}
	for name, content := range map[string]string{
		"orders":               "a.cpp b.cpp m.cpp\na.cpp m.cpp b.cpp\nb.cpp a.cpp m.cpp\n",
		"expect":               "exit 0\n",
		"expect.txt":           "exit 0\n",
		"a.cpp":                "#include \"a.inl\"\n",
		"main.cpp":             "int x();\nint main() { return x(); }\n",
		"m.cpp":                "extern \"C\" int printf(const char*, ...);\nint a();\nint b();\nint main() { printf(\"%d %d\\n\", a(), b()); }\n",
		"x.cpp":                testCopiesOfCodeAndDataStayAsWrittenC,
		"v.h":                  headerOfMacros,
		"SHA256SUMS":           checksums,
		"checksums.txt":        checksums,
		"ToolchainVersion.txt": "v26_clang\n",
	} {
		files["tests/one/"+name] = content
		files["tests/two/"+name] = content
	}
	root := gitRepo(t, files)
	run := slopfix.CheckTree(root)
	assert.Empty(t, run.Findings)
	assert.Empty(t, run.Kept)
	assert.Equal(t, files, fixedFiles(t, root, slopfix.Request{}, files))
}

// A copy that nothing else reads loses its shared functions, and never its last one.
func TestACopyNeverEndsWithNoCode(t *testing.T) {
	files := map[string]string{"a/run.ts": script, "b/run.ts": script}
	got := fixedFiles(t, gitRepo(t, files), nearDuplicateOnly, files)
	assert.Equal(t, script, got["a/run.ts"])
	assert.NotContains(t, got["b/run.ts"], "function read")
	assert.Contains(t, got["b/run.ts"], testACopyNeverEndsWithNoCodeCpp)
}

// A function that another file or the rest of the copy calls is one the copy needs.
func TestACopyKeepsEachFunctionItsReadersCall(t *testing.T) {
	const spare = "int spare() { return 1; }\n"
	const needed = "int helper() {\n  return 2;\n}\nint used() {\n  return 3;\n}\nint main() {\n  return helper();\n}\n"
	files := map[string]string{
		"a/unit.cpp":  spare + needed,
		"a/other.cpp": "int spare();\nint also() { return spare(); }\n",
		"b/unit.cpp":  spare + needed,
		"b/more.cpp":  "int used();\nint also() { return used(); }\n",
	}
	root := gitRepo(t, files)
	assert.Equal(t, []string{"b/unit.cpp repo/near-duplicate"}, pathsOf(checkOnly(root, slopfix.IDNearDuplicate)))
	got := fixedFiles(t, root, nearDuplicateOnly, files)
	assert.Equal(t, needed, got["b/unit.cpp"])
	assert.Equal(t, spare+needed, got["a/unit.cpp"])
	assert.Empty(t, checkOnly(root, slopfix.IDNearDuplicate))
}

// Go refuses an import with no user, so a function that names one stays.
func TestACopiedGoFileKeepsTheUserOfAnImport(t *testing.T) {
	tool := "package tool\n\nimport \"fmt\"\n\nfunc Prints() {\n\tfmt.Println()\n}\n\nfunc Counts() int {\n\treturn 1\n}\n"
	files := map[string]string{"a/tool.go": tool, "b/tool.go": tool}
	got := fixedFiles(t, gitRepo(t, files), nearDuplicateOnly, files)
	assert.Contains(t, got["b/tool.go"], "fmt.Println()")
	assert.NotContains(t, got["b/tool.go"], "Counts")
}

// A page can carry code. The cut takes the shared prose and leaves the fence whole.
func TestACopiedPageKeepsItsCodeBlock(t *testing.T) {
	const fence = "```c\nint main() { return x(); }\n```\n"
	page := testACopiedPageKeepsItsCodeBlockMd + fence
	files := map[string]string{"a/run.md": page, "b/run.md": page}
	root := gitRepo(t, files)
	got := fixedFiles(t, root, nearDuplicateOnly, files)
	assert.Contains(t, got["b/run.md"], fence)
	assert.NotContains(t, got["b/run.md"], "The build")
	assert.NotContains(t, got["b/run.md"], "The run")
	assert.Empty(t, checkOnly(root, slopfix.IDNearDuplicate))
}

func TestATextFileOfDataStaysAsWritten(t *testing.T) {
	for name, content := range map[string]string{
		"checksums.txt":        checksums,
		"ToolchainVersion.txt": "v26_clang\n",
		"orders.txt":           "a.cpp b.cpp\nb.cpp a.cpp\n",
	} {
		assert.Empty(t, slopfix.CheckContent(name, content), name)
		fixed := slopfix.Fix(slopfix.Request{Path: name, Content: content})
		assert.False(t, fixed.Changed, name)
		assert.Equal(t, content, fixed.Text)
		assert.Empty(t, fixed.Kept, name)
	}
}

// A .txt file of sentences is prose, and a checksum between them stays a line.
func TestATextFileOfProseIsStillRead(t *testing.T) {
	line, _, _ := strings.Cut(checksums, "\n")
	fixed := slopfix.Fix(slopfix.Request{Path: "notes.txt", Content: "The build writes\nthis digest.\n" + line + "\nThe check reads\nit back.\n"})
	assert.Equal(t, "The build writes this digest.\n"+line+"\nThe check reads it back.\n", fixed.Text)
}

// checksums is what sha256sum writes, and what `sha256sum -c` reads a line at a time.
//
//go:embed testdata/checksums-case.txt
var checksums string

//go:embed testdata/header-of-macros.h
var headerOfMacros string

//go:embed testdata/test-files-each-directory-needs-are-not-copies.json
var testFilesEachDirectoryNeedsAreNotCopiesJson string

//go:embed testdata/test-build-tool-files-in-each-action-are-not-copies.json
var testBuildToolFilesInEachActionAreNotCopiesJson string

//go:embed testdata/test-copies-of-code-and-data-stay-as-written.c
var testCopiesOfCodeAndDataStayAsWrittenC string

//go:embed testdata/test-a-copy-never-ends-with-no-code.cpp
var testACopyNeverEndsWithNoCodeCpp string

//go:embed testdata/test-a-copied-page-keeps-its-code-block.md
var testACopiedPageKeepsItsCodeBlockMd string
