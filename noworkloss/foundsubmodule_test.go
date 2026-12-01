package noworkloss

import (
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// pushedSuperproject gives the superproject a bare origin that holds its branch.
func pushedSuperproject(t *testing.T) (dir, sub string) {
	t.Helper()
	dir, sub = newRepoWithSubmodule(t)
	bare := filepath.Join(t.TempDir(), "origin.git")
	git(t, dir, "init", "-q", "--bare", bare)
	git(t, dir, "remote", "add", "origin", bare)
	git(t, dir, "push", "-q", "-u", "origin", fixtureBranch)
	return dir, sub
}

// A submodule whose work cannot reach its remote keeps the work to itself.
// The parent must not push a gitlink that names a commit no remote holds.
func TestFoundWorkLeavesTheGitlinkOfAnUnpushedSubmodule(t *testing.T) {
	dir, sub := pushedSuperproject(t)
	git(t, sub, "remote", "set-url", "origin", filepath.Join(t.TempDir(), "missing.git"))
	writeAt(t, sub, "new.go", "package a\n")
	head := gitOutput(t, dir, "rev-parse", "HEAD")

	got := commitFound(dir, "s", 0)

	require.Len(t, got, 1, "only the submodule reports")
	assert.Equal(t, sub, got[0].root)
	assert.Contains(t, got[0].failure, "the push was refused")
	assert.Equal(t, head, gitOutput(t, dir, "rev-parse", "HEAD"), "the parent records no gitlink to an unpushed commit")
}

// The parent still records a gitlink that the submodule pushed.
func TestFoundWorkRecordsTheGitlinkOfAPushedSubmodule(t *testing.T) {
	dir, sub := pushedSuperproject(t)
	writeAt(t, sub, "new.go", "package a\n")

	got := commitFound(dir, "s", 0)

	require.Len(t, got, 2)
	for _, res := range got {
		assert.Empty(t, res.failure)
		assert.True(t, res.pushed)
	}
	assert.Equal(t, gitOutput(t, sub, "rev-parse", "HEAD"), gitOutput(t, dir, "rev-parse", "HEAD:sub"))
}

// Git fetches a submodule pin by its hash, so no remote-tracking ref of the
// submodule holds it. The pin is on a remote all the same.
func TestASubmoduleAtItsRemotePinHoldsNoFoundWork(t *testing.T) {
	dir, sub := pushedSuperproject(t)
	git(t, sub, "checkout", "-q", "--detach")
	git(t, sub, "update-ref", "-d", "refs/remotes/origin/HEAD")
	git(t, sub, "update-ref", "-d", "refs/remotes/origin/"+fixtureBranch)

	work, err := probeFound(sub)
	require.NoError(t, err)
	assert.False(t, work.any(), "a pin the superproject pushed is not found work")
	assert.Empty(t, commitFound(dir, "s", 0))

	moveSubmodule(t, sub)
	work, err = probeFound(sub)
	require.NoError(t, err)
	assert.Positive(t, work.ahead, "a commit past the pin is found work")
}
