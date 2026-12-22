package noworkloss

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/wow-look-at-my/slopfix/terminal"
)

// Every compound shell form gets walked. A destructive command hidden in a
// loop body or a case arm is still a destructive command.
func TestDeniesInsideEveryCompoundForm(t *testing.T) {
	dir := newRepo(t)
	modify(t, dir)
	for _, c := range []string{
		"if true; then git reset --hard; fi",
		"if false; then echo no; else git reset --hard; fi",
		"while true; do git reset --hard; done",
		"for f in a b; do git reset --hard; done",
		"case x in x) git reset --hard ;; esac",
		"nuke() { git reset --hard; }",
		"time git reset --hard",
		"{ git reset --hard; }",
	} {
		require.NotEmpty(t, ask(t, dir, c), "expected DENY for %q", c)
	}
}

// A syntax check never runs the script. The same script without -n still
// denies, which makes the allow a property of -n.
func TestSyntaxCheckDoesNotRunTheScript(t *testing.T) {
	dir := newRepo(t)
	modify(t, dir)
	writeAt(t, dir, "deploy.sh", "#!/bin/bash\necho hi > src.txt\n")

	for _, c := range []string{
		"bash -n deploy.sh",
		"bash --noexec deploy.sh",
		"bash -nx deploy.sh",
		"sh -n deploy.sh",
	} {
		assert.Empty(t, ask(t, dir, c), "expected ALLOW for %q", c)
	}
	require.NotEmpty(t, ask(t, dir, "bash deploy.sh"), "the same script without -n must still deny")
}

// A shell runs an APE binary as a program, so the walk judges the call and never
// parses the machine code. A large script that is not an APE still blocks.
func TestShellRunsAnAPEAsAProgram(t *testing.T) {
	dir := newRepo(t)
	modify(t, dir)
	body := strings.Repeat("\x00\x01binary", terminal.MaxScriptBytes/8+1)
	for _, magic := range []string{"MZqFpD='\n", "jartsr='\n", "APEDBG='\n"} {
		writeAt(t, dir, "build/tool", magic+body)
		for _, c := range []string{"sh build/tool check .", "bash build/tool", "sh -e ./build/tool fix"} {
			assert.Empty(t, ask(t, dir, c), "expected ALLOW for %q with %q", c, magic)
		}
		require.NotEmpty(t, ask(t, dir, "sh build/tool reset --hard; git reset --hard"), "a later call is still judged")
	}
	writeAt(t, dir, "build/big.sh", "#!/bin/sh\n"+strings.Repeat("echo hi\n", terminal.MaxScriptBytes/8+1))
	require.NotEmpty(t, ask(t, dir, "sh build/big.sh"), "a large script that is not an APE still blocks")
}

func TestDeniesThroughMoreWrappers(t *testing.T) {
	dir := newRepo(t)
	modify(t, dir)
	for _, c := range []string{
		"nohup git reset --hard",
		"setsid git reset --hard",
		"nice git reset --hard",
		// The flag values below must not be mistaken for the program.
		"nice -n 10 git reset --hard",
		"ionice -c 3 git reset --hard",
		"env -u FOO git reset --hard",
		"sudo -u root git reset --hard",
	} {
		require.NotEmpty(t, ask(t, dir, c), "expected DENY for %q", c)
	}

	// The loop above preserved that edit, so this needs its own dirty tree.
	writeAt(t, dir, "tracked.go", "package a\n// edited again\n")

	// A bare `git checkout` names no provenance route, since the piped word
	preserved(t, dir, "echo x | xargs -n 1 git checkout")
}

// A cd only carries where the shell itself carries it. These pin the
// difference rather than leaving it to be rediscovered.
func TestCdScopeFollowsTheShell(t *testing.T) {
	dir := newRepo(t)
	modify(t, dir)
	clean := newRepoAt(t)

	// A cd inside a subshell does not move the commands after it. Asked of the
	// destruction half, which is the half that can tell the cases apart.
	assert.Empty(t, lossOnly(t, clean, "(cd "+dir+" && git status) && git reset --hard"),
		"the cd was contained in the subshell, so the reset ran in the clean repo")

	// A cd in a sequence does: the reset ran against the dirty repo.
	_, notices := lossOnlyNotices(t, clean, "cd "+dir+" && git reset --hard")
	assert.NotEmpty(t, notices)
}

func TestRelativeAndAbsoluteCdBothResolve(t *testing.T) {
	dir := newRepo(t)
	modify(t, dir)
	parent := filepath.Dir(dir)
	base := filepath.Base(dir)

	assert.NotEmpty(t, ask(t, parent, "cd "+base+" && git reset --hard"), "relative cd")
	assert.NotEmpty(t, ask(t, parent, "cd "+dir+" && git reset --hard"), "absolute cd")
}

// `cd -` goes wherever the shell was last, which this hook cannot know.
func TestCdDashIsUnknowable(t *testing.T) {
	dir := newRepo(t)
	r := ask(t, dir, "cd - && git reset --hard")
	require.NotEmpty(t, r)
	assert.Contains(t, r, "cannot tell")
}

// newRepoAt builds another clean repository without re-pointing HOME, so a
// test can hold several repositories together.
func newRepoAt(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	dir, err := filepath.EvalSymlinks(dir)
	require.NoError(t, err)
	git(t, dir, "init", "-q", "-b", fixtureBranch)
	git(t, dir, "config", "user.email", "guard@example.com")
	git(t, dir, "config", "user.name", "Guard")
	writeAt(t, dir, "tracked.go", "package a\n")
	git(t, dir, "add", "-A")
	git(t, dir, "commit", "-qm", "initial")
	return dir
}
