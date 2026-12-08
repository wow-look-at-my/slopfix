package cmd

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The shim runs each command as the clean-bash hook would rewrite it.
func TestTheShimRewritesAsTheHookDoes(t *testing.T) {
	dir := t.TempDir()
	cases := []struct {
		tool string
		args []string
		want string
	}{
		{"rm", []string{"-rf", "build"}, "recycler trash build"},
		{"rm", []string{"a b"}, "recycler trash 'a b'"},
		{"find", []string{".", "-name", "*.o", "-delete"}, "find . -name '*.o' -exec recycler trash {} +"},
		{"docker", []string{"compose", "restart", "web"}, "docker compose up -d --force-recreate web"},
	}
	for _, c := range cases {
		command, err := quoteCommand(c.tool, c.args)
		require.NoError(t, err)
		assert.Equal(t, c.want, strings.TrimSpace(shimRewrite(command, dir)), command)
	}
}

// A command no hook rewrites comes back unchanged, so the shim runs the real
// program with the arguments as given.
func TestTheShimLeavesAnOrdinaryCommandAlone(t *testing.T) {
	dir := t.TempDir()
	for _, args := range [][]string{{"git", "status"}, {"find", ".", "-name", "x"}, {"docker", "ps"}} {
		command, err := quoteCommand(args[0], args[1:])
		require.NoError(t, err)
		assert.Equal(t, command, shimRewrite(command, dir))
	}
}

// An rm flag recycler cannot take is a hook refusal. The shim keeps the
// real rm for it, as a script that calls rm expects.
func TestTheShimKeepsTheToolForARefusedCommand(t *testing.T) {
	command, err := quoteCommand("rm", []string{"--one-file-system", "x"})
	require.NoError(t, err)
	assert.Equal(t, command, shimRewrite(command, t.TempDir()))
}

func TestWithoutDirTakesTheShimsOffPath(t *testing.T) {
	assert.Equal(t, "/usr/bin:/bin", withoutDir("/p/bin:/usr/bin:/p/bin/:/bin", "/p/bin"))
	assert.Equal(t, "/a:/b", withoutDir("/a:/b", ""))
}

// shimRoot makes a plugin root whose bin holds the named shims, and puts a
// recycler on PATH.
func shimRoot(t *testing.T, tools ...string) string {
	t.Helper()
	root := t.TempDir()
	bin := t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Join(root, "bin"), 0o755))
	for _, tool := range tools {
		require.NoError(t, os.WriteFile(filepath.Join(root, "bin", tool), []byte("#!/bin/sh\n"), 0o755))
	}
	require.NoError(t, os.WriteFile(filepath.Join(bin, "recycler"), []byte("#!/bin/sh\n"), 0o755))
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	return root
}

// A find -delete runs as written when the find shim is there.
func TestAFindDeleteRunsAsWrittenWithTheShim(t *testing.T) {
	root := shimRoot(t, "find")
	t.Setenv("CLAUDE_PLUGIN_ROOT", root)
	payload := autoCall("PreToolUse", "auto", "Bash", "toolu_f1", map[string]any{"command": "find . -name x -delete"})
	assert.Empty(t, guarded(t, payload, "clean-bash").Stdout)
}
