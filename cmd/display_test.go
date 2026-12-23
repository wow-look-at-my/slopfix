package cmd

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// opusSession stubs the translator with a result, and answers the transcript of a session it translates.
func opusSession(t *testing.T, result string) string {
	t.Helper()
	script, err := filepath.Abs("../translate/testdata/claude.sh")
	require.NoError(t, err)
	dir := t.TempDir()
	t.Setenv("TMPDIR", dir)
	t.Setenv("CLAUDE_CODE_EXECPATH", script)
	t.Setenv("STUB_SEEN", filepath.Join(dir, "seen"))
	t.Setenv("STUB_JSON", encode(map[string]any{"result": result}))
	t.Setenv("SLOPFIX_TRANSLATE", "")
	t.Setenv("CLAUDE_CODE_SESSION_ATTENDED", "1")
	path := filepath.Join(dir, "t.jsonl")
	require.NoError(t, os.WriteFile(path, []byte(`{"type":"assistant","message":{"model":"claude-opus-5-6"}}`+"\n"), 0o600))
	return path
}

// answered runs every guard on a flush, and answers the text it puts on screen.
func answered(t *testing.T, transcript string, index int, final bool, delta string) (string, bool) {
	t.Helper()
	running, write, err := hookSelection(nil)
	require.NoError(t, err)
	res := dispatch([]byte(envelope(map[string]any{
		"hook_event_name": "MessageDisplay", "transcript_path": transcript, "message_id": t.Name(),
		"index": index, "final": final, "delta": delta,
	})), running, write)
	spec, _ := decode(res.Stdout)["hookSpecificOutput"].(map[string]any)
	text, ok := spec["displayContent"].(string)
	return text, ok
}

const spoken = "The seam owes a proof, and the gate at 19:10 PST reads red until somebody pays the debt that the base left on it."

// The links, the times and the notes land on the translated text, not on the text it replaced.
func TestEveryDisplayGuardReadsTheTranslation(t *testing.T) {
	path := opusSession(t, "I fixed the parser in PazerOP/foo#42 at about 19:10 PST. Your call whether to ship it.")
	text, ok := answered(t, path, 0, true, spoken)
	require.True(t, ok)
	assert.Contains(t, text, "](https://github.com/PazerOP/foo/")
	assert.Contains(t, text, "7:10 pm PST")
	assert.Contains(t, text, "ask-properly")
	assert.NotContains(t, text, "seam")
}

func TestAHeldFlushShowsAnEmptyText(t *testing.T) {
	path := opusSession(t, "The check on this part has not run yet, and CI stays red until it does.")
	text, ok := answered(t, path, 0, false, spoken+"\n")
	assert.True(t, ok, "no displayContent leaves the original on screen")
	assert.Empty(t, text)
	text, _ = answered(t, path, 1, true, "")
	assert.Equal(t, "The check on this part has not run yet, and CI stays red until it does.", text)
}

func TestAHeldMessageComesBackWhenTheTranslationFails(t *testing.T) {
	path := opusSession(t, "No.")
	answered(t, path, 0, false, "The seam owes a proof, and the gate reads red until somebody pays\n")
	text, _ := answered(t, path, 1, true, "the debt that the base left on it, whoever that was.")
	assert.Contains(t, text, "The seam owes a proof, and the gate reads red until somebody pays\nthe debt that the base left on it, whoever that was.")
	assert.Contains(t, text, "> Not translated: ")
}
