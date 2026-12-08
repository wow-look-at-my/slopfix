package cmd

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/wow-look-at-my/slopfix/rules"
	"github.com/wow-look-at-my/slopfix/table"
)

// autoCall builds a payload of an event in a permission mode.
func autoCall(event, mode, tool, id string, input map[string]any) string {
	return envelope(map[string]any{
		"session_id":      "automode-test",
		"hook_event_name": event,
		"permission_mode": mode,
		"tool_name":       tool,
		"tool_use_id":     id,
		"tool_input":      input,
	})
}

func specOf(t *testing.T, res hookResult) map[string]any {
	t.Helper()
	spec, _ := decode(res.Stdout)["hookSpecificOutput"].(map[string]any)
	require.NotNil(t, spec, "stdout: %s", res.Stdout)
	return spec
}

// Outside auto mode the rewrite goes out as updatedInput, as before.
func TestARewriteOutsideAutoModeStaysARewrite(t *testing.T) {
	rewrite := hookResult{Stdout: `{"hookSpecificOutput":{"hookEventName":"PreToolUse","updatedInput":{"command":"after"}}}`}
	for _, mode := range []string{"default", "acceptEdits", "bypassPermissions", "plan", ""} {
		payload := autoCall("PreToolUse", mode, "Bash", "toolu_1", map[string]any{"command": "before"})
		res := preToolUse([]byte(payload), []guard{fake("a", rewrite, &[]string{})}, writeSelection{})
		spec := specOf(t, res)
		assert.Equal(t, map[string]any{"command": "after"}, spec["updatedInput"], mode)
		assert.Nil(t, spec["permissionDecision"], mode)
	}
}

// In auto mode a command rewrite is a refusal that quotes the new command,
// and carries no updatedInput for auto mode to refuse again.
func TestABashRewriteInAutoModeIsARefusalWithTheNewCommand(t *testing.T) {
	rewrite := hookResult{Stdout: `{"hookSpecificOutput":{"hookEventName":"PreToolUse","updatedInput":{"command":"recycler trash x","description":"d"}},"suppressOutput":true}`}
	payload := autoCall("PreToolUse", "auto", "Bash", "toolu_1", map[string]any{"command": "rm -rf x", "description": "d"})
	res := preToolUse([]byte(payload), []guard{fake("a", rewrite, &[]string{})}, writeSelection{})
	spec := specOf(t, res)
	assert.Equal(t, "deny", spec["permissionDecision"])
	assert.Nil(t, spec["updatedInput"])
	reason := spec["permissionDecisionReason"].(string)
	assert.Contains(t, reason, "- set `command` to \"recycler trash x\"")
	assert.NotContains(t, reason, "description")
	assert.NotContains(t, res.Stdout, "suppressOutput")
}

// An allow from a guard does not survive the refusal.
func TestARefusalOverridesAnAllow(t *testing.T) {
	rewrite := hookResult{Stdout: `{"hookSpecificOutput":{"hookEventName":"PreToolUse","updatedInput":{"command":"b"}}}`}
	allow := hookResult{Stdout: `{"hookSpecificOutput":{"hookEventName":"PreToolUse","permissionDecision":"allow"}}`}
	payload := autoCall("PreToolUse", "auto", "Bash", "toolu_1", map[string]any{"command": "a"})
	res := preToolUse([]byte(payload), []guard{fake("a", rewrite, &[]string{}), fake("b", allow, &[]string{})}, writeSelection{})
	assert.Equal(t, "deny", specOf(t, res)["permissionDecision"])
}

// A long text field is quoted as the span that changed, not whole.
func TestALongFieldIsQuotedAsTheChangedSpan(t *testing.T) {
	long := strings.Repeat("keep this. ", 60)
	before := map[string]any{"prompt": long + "Want me to fix it? " + long}
	after := map[string]any{"prompt": long + long}
	reason := rewriteRefusal("Agent", before, after)
	assert.Contains(t, reason, `replace "Want me to fix it? " with ""`)
	assert.Less(t, len(reason), 400)
}

// A key the rewrite adds is named with its value.
func TestAnAddedKeyIsNamed(t *testing.T) {
	reason := rewriteRefusal("Agent", map[string]any{"prompt": "p"}, map[string]any{"prompt": "p", "model": "haiku"})
	assert.Contains(t, reason, "- add `model`: \"haiku\"")
}

// A shell redirect is quoted as the model must type it, not as a JSON escape.
func TestARefusalQuotesARedirectAsTyped(t *testing.T) {
	reason := rewriteRefusal("Bash", map[string]any{"command": "a 2>&1 | tail"}, map[string]any{"command": "a > b && c < d"})
	assert.Contains(t, reason, `"a > b && c < d"`)
	assert.NotContains(t, reason, `\u00`+"3e")
}

// A Write repair in auto mode goes out with no updatedInput, and PostToolUse
// puts the repair on disk.
func TestAWriteRepairInAutoModeLandsAfterTheWrite(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "a.go")
	rewrite := hookResult{Stdout: envelope(map[string]any{"hookSpecificOutput": map[string]any{
		"hookEventName":     "PreToolUse",
		"updatedInput":      map[string]any{"file_path": path, "content": "func x() {}\n"},
		"additionalContext": "slopfix repaired this write",
	}})}
	input := map[string]any{"file_path": path, "content": "// This used to read the flag.\nfunc x() {}\n"}
	res := preToolUse([]byte(autoCall("PreToolUse", "auto", "Write", "toolu_w1", input)), []guard{fake("a", rewrite, &[]string{})}, writeSelection{})
	spec := specOf(t, res)
	assert.Nil(t, spec["updatedInput"])
	assert.Nil(t, spec["permissionDecision"])
	assert.Equal(t, "slopfix repaired this write", spec["additionalContext"])

	require.NoError(t, os.WriteFile(path, []byte(input["content"].(string)), 0o644))
	post := applyDeferred([]byte(autoCall("PostToolUse", "auto", "Write", "toolu_w1", input)))
	assert.Empty(t, post.Stdout)
	got, err := os.ReadFile(path)
	require.NoError(t, err)
	assert.Equal(t, "func x() {}\n", string(got))

	again := applyDeferred([]byte(autoCall("PostToolUse", "auto", "Write", "toolu_w1", input)))
	assert.Empty(t, again.Stdout, "a repair applies once")
}

// An Edit repair replaces the text the Edit wrote.
func TestAnEditRepairReplacesTheWrittenText(t *testing.T) {
	path := filepath.Join(t.TempDir(), "a.md")
	require.NoError(t, os.WriteFile(path, []byte("head\nIt don't work.\ntail\n"), 0o644))
	require.NoError(t, putOnDisk(deferredRepair{Tool: "Edit", Path: path, Original: "It don't work.", Repaired: "It does not work."}))
	got, err := os.ReadFile(path)
	require.NoError(t, err)
	assert.Equal(t, "head\nIt does not work.\ntail\n", string(got))
}

// A repair that cannot go on disk says so, and names the command that does it.
func TestARepairThatCannotLandIsReported(t *testing.T) {
	path := filepath.Join(t.TempDir(), "a.md")
	require.NoError(t, os.WriteFile(path, []byte("x\nx\n"), 0o644))
	call := callInfo{SessionID: "automode-test", ToolUseID: "toolu_e2"}
	require.NoError(t, saveRepair(call, deferredRepair{Tool: "Edit", Path: path, Original: "x", Repaired: "y"}))
	post := applyDeferred([]byte(autoCall("PostToolUse", "auto", "Edit", "toolu_e2", map[string]any{})))
	ctx := specOf(t, post)["additionalContext"].(string)
	assert.Contains(t, ctx, "occurs 2 times")
	assert.Contains(t, ctx, "slopfix fix "+path)
}

// A write rewrite that touches a field other than the text is a refusal.
func TestAWriteRewriteOfThePathIsARefusal(t *testing.T) {
	_, ok := writeRepair("Write", map[string]any{"file_path": "a", "content": "x"}, map[string]any{"file_path": "b", "content": "x"})
	assert.False(t, ok)
}

// The real write guard, run end to end in auto mode, keeps the write as Claude
// sent it.
func TestTheWriteGuardInAutoModeSendsNoUpdatedInput(t *testing.T) {
	path := filepath.Join(t.TempDir(), "a.go")
	payload := autoCall("PreToolUse", "auto", "Write", "toolu_w3", map[string]any{"file_path": path, "content": "// This used to read the flag.\nfunc x() {}\n"})
	res := guarded(t, payload, "tombstones")
	assert.NotContains(t, res.Stdout, "updatedInput")
	assert.NotContains(t, res.Stdout, `"deny"`)
	_, err := os.Stat(filepath.Join(repairDir("automode-test"), "toolu_w3.json"))
	assert.NoError(t, err, "the repair waits for PostToolUse")
}

// The real agent-launch guard, in auto mode, lets an Explore call with no model
// run and names the model for the next call.
func TestAgentLaunchInAutoModeRunsAndNamesTheModel(t *testing.T) {
	t.Setenv("CLAUDE_CODE_SUBAGENT_MODEL_FORCE", "")
	payload := autoCall("PreToolUse", "auto", "Agent", "toolu_a1", map[string]any{"prompt": "Find the hook.", "subagent_type": "Explore", "description": "find"})
	spec := specOf(t, guarded(t, payload, "agent-launch"))
	assert.Nil(t, spec["permissionDecision"])
	assert.Nil(t, spec["updatedInput"])
	note := spec["additionalContext"].(string)
	assert.Contains(t, note, "ran as you wrote it")
	assert.Contains(t, note, "- add `model`: \"haiku\"")
	assert.NotContains(t, note, "Find the hook.", "an unchanged field is not quoted")
}

// The real laziness guard, in auto mode, lets each prompt it repairs run. The
// note holds the repaired prompt, or the changed span of a long one.
func TestLazinessInAutoModeRunsAndNotesTheRepair(t *testing.T) {
	for _, c := range table.MustLoad(rules.FS, "laziness-tool").Tests {
		if c.Out == c.In || c.Out == "" {
			continue
		}
		payload := autoCall("PreToolUse", "auto", "Agent", "toolu_l1", map[string]any{"prompt": c.In, "subagent_type": "Explore", "model": "haiku"})
		spec := specOf(t, guarded(t, payload, "laziness"))
		assert.Nil(t, spec["permissionDecision"], c.In)
		assert.Nil(t, spec["updatedInput"], c.In)
		note := spec["additionalContext"].(string)
		if len(c.Out) <= fullValueCap {
			assert.Contains(t, note, quote(c.Out), c.In)
			continue
		}
		from, to := changedSpan(c.In, c.Out)
		assert.Contains(t, note, fmt.Sprintf("replace %q with %q", from, to), c.In)
	}
}

// A subagent in auto mode gets the laziness rule as context. Other modes cut
// the sentences from the prompt, so they get nothing.
func TestASubagentInAutoModeGetsTheLazinessRule(t *testing.T) {
	payload := envelope(map[string]any{"hook_event_name": "SubagentStart", "permission_mode": "auto", "session_id": "s", "agent_type": "Explore"})
	spec := specOf(t, guarded(t, payload, "laziness"))
	assert.Equal(t, subagentRule, spec["additionalContext"])

	other := envelope(map[string]any{"hook_event_name": "SubagentStart", "permission_mode": "default", "session_id": "s", "agent_type": "Explore"})
	assert.Empty(t, guarded(t, other, "laziness").Stdout)
}

// A command that clean-bash only reshapes runs as written, with a note.
func TestAFormOnlyBashRewriteRunsWithANote(t *testing.T) {
	payload := autoCall("PreToolUse", "auto", "Bash", "toolu_b1", map[string]any{"command": "go build ./... 2>&1 | tail -5"})
	res := guarded(t, payload, "clean-bash")
	spec := specOf(t, res)
	assert.Nil(t, spec["permissionDecision"])
	assert.Nil(t, spec["updatedInput"])
	assert.Contains(t, spec["additionalContext"], "ran as you wrote it")
}

// An rm runs as written when the plugin's rm shim carries out the recycle,
// and says nothing. With no shim it stays a refusal.
func TestAnRmRunsAsWrittenOnlyWhenTheShimIsThere(t *testing.T) {
	payload := autoCall("PreToolUse", "auto", "Bash", "toolu_b2", map[string]any{"command": "rm -rf build"})

	t.Setenv("CLAUDE_PLUGIN_ROOT", "")
	assert.Equal(t, "deny", specOf(t, guarded(t, payload, "clean-bash"))["permissionDecision"])

	root := t.TempDir()
	bin := t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Join(root, "bin"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(root, "bin", "rm"), []byte("#!/bin/sh\n"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(bin, "recycler"), []byte("#!/bin/sh\n"), 0o755))
	t.Setenv("CLAUDE_PLUGIN_ROOT", root)
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	assert.Empty(t, guarded(t, payload, "clean-bash").Stdout)
}
