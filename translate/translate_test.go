package translate

import _ "embed"

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const jargon = "The proof is owed on the seam, whose base cannot be read, and every write is refused until the guard reads honest again."
const plain = "I still have to prove that this part works. The guard cannot read its base commit, so it refuses every write until that is fixed."

// stub puts a fake CLI in place of claude, and answers the file that records what it saw.
func stub(t *testing.T, result string, failed bool) string {
	t.Helper()
	script, err := filepath.Abs("testdata/claude.sh")
	require.NoError(t, err)
	answer, err := json.Marshal(map[string]any{"is_error": failed, "result": result})
	require.NoError(t, err)
	dir := t.TempDir()
	seen := filepath.Join(dir, "seen")
	t.Setenv("TMPDIR", dir)
	t.Setenv("CLAUDE_CODE_EXECPATH", script)
	t.Setenv("STUB_SEEN", seen)
	t.Setenv("STUB_JSON", string(answer))
	t.Setenv(attendedEnv, "1")
	t.Setenv(switchEnv, "")
	t.Setenv(fromEnv, "")
	t.Setenv(modelEnv, "")
	return seen
}

// announced marks a model that the CLI names in an attachment, before that model speaks.
const announced = "announced:"

func transcript(t *testing.T, models ...string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "t.jsonl")
	var lines strings.Builder
	for _, model := range models {
		record := map[string]any{"type": "assistant", "message": map[string]any{"model": model}}
		if named, ok := strings.CutPrefix(model, announced); ok {
			record = map[string]any{"type": "attachment", "attachment": map[string]any{"type": "model", "identity": map[string]any{"modelId": named}}}
		}
		entry, err := json.Marshal(record)
		require.NoError(t, err)
		lines.Write(entry)
		lines.WriteString("\n" + `{"type":"user","message":{}}` + "\n")
	}
	require.NoError(t, os.WriteFile(path, []byte(lines.String()), 0o600))
	return path
}

func flush(t *testing.T, transcript string, index int, final bool, delta string) Outcome {
	t.Helper()
	payload, err := json.Marshal(input{TranscriptPath: transcript, MessageID: "m", Index: index, Final: final, Delta: delta})
	require.NoError(t, err)
	return Flush(payload)
}

func TestAWholeMessageIsTranslated(t *testing.T) {
	seen := stub(t, plain, false)
	assert.Equal(t, Outcome{Whole: true, Text: plain}, flush(t, transcript(t, defaultFrom), 0, true, jargon))

	call, err := os.ReadFile(seen)
	require.NoError(t, err)
	assert.Contains(t, string(call), "switch=0\n", "the child must not translate its own answer")
	assert.Contains(t, string(call), "arg="+defaultModel+"\n")
	assert.Contains(t, string(call), "<message>\n"+jargon+"\n</message>")
}

func TestATerminalMessageIsHeldUntilItIsWhole(t *testing.T) {
	seen := stub(t, plain, false)
	path := transcript(t, defaultFrom)
	half := strings.Index(jargon, "and every")
	assert.Equal(t, Outcome{Hold: true}, flush(t, path, 0, false, jargon[:half]))
	assert.Equal(t, Outcome{Hold: true}, flush(t, path, 1, false, jargon[half:]+"\n"))
	assert.Equal(t, Outcome{Whole: true, Text: plain}, flush(t, path, 2, true, ""))

	call, err := os.ReadFile(seen)
	require.NoError(t, err)
	assert.Contains(t, string(call), jargon)
	assert.False(t, exists(filepath.Join(stateDir(), "message-"+key("m"))), "the held flushes must go")
}

// The CLI already shows a flush that was not held, so the last flush must not repeat it or wait forever.
func TestALostFlushDoesNotBlockTheRest(t *testing.T) {
	stub(t, plain, false)
	path := transcript(t, defaultFrom)
	flush(t, path, 1, false, "held.\n")
	assert.Equal(t, Outcome{Whole: true, Text: "held.\nlast."}, flush(t, path, 2, true, "last."))
}

func TestWhoIsTranslated(t *testing.T) {
	for name, c := range map[string]struct {
		models []string
		env    map[string]string
		want   bool
	}{
		"the source model":                  {models: []string{defaultFrom}, want: true},
		"a variant of the source model":     {models: []string{defaultFrom + "[1m]"}, want: true},
		"another model":                     {models: []string{"claude-sonnet-5-6"}},
		"the newest message decides":        {models: []string{defaultFrom, "claude-sonnet-5-6"}},
		"a message the CLI wrote is passed": {models: []string{defaultFrom, "<synthetic>"}, want: true},
		"no model is known":                 {},
		"the first message of a session":    {models: []string{announced + defaultFrom}, want: true},
		"a switch to the source model":      {models: []string{"claude-sonnet-5-6", announced + defaultFrom}, want: true},
		"a switch to another model":         {models: []string{defaultFrom, announced + "claude-sonnet-5-6"}},
		"the guard is off":                  {models: []string{defaultFrom}, env: map[string]string{switchEnv: "0"}},
		"a script reads the output":         {models: []string{defaultFrom}, env: map[string]string{attendedEnv: "0"}},
		"another source is set":             {models: []string{"claude-x"}, env: map[string]string{fromEnv: "claude-x"}, want: true},
	} {
		t.Run(name, func(t *testing.T) {
			stub(t, plain, false)
			for k, v := range c.env {
				t.Setenv(k, v)
			}
			got := flush(t, transcript(t, c.models...), 0, true, jargon)
			if c.want {
				assert.Equal(t, plain, got.Text)
				return
			}
			assert.Equal(t, Outcome{}, got)
		})
	}
}

func TestAShortNoteStaysAsItIs(t *testing.T) {
	seen := stub(t, plain, false)
	note := "Running the tests now.\n\n```\n" + jargon + "\n```"
	assert.Equal(t, Outcome{Whole: true, Text: note}, flush(t, transcript(t, defaultFrom), 0, true, note))
	assert.False(t, exists(seen), "code does not count as prose")
}

// A reader must get the whole original and the reason whenever the translation is not safe to show.
func TestAFailureShowsTheOriginalAndTheReason(t *testing.T) {
	linked := jargon + " See https://example.com/a/b."
	fenced := jargon + testAFailureShowsTheOriginalAndTheReasonMd
	for name, c := range map[string]struct {
		message, result string
		failed          bool
		env             map[string]string
		reason          string
	}{
		"the call fails":               {message: jargon, result: "Not logged in", failed: true, reason: "Not logged in"},
		"no JSON":                      {message: jargon, env: map[string]string{"STUB_JSON": "boom", "STUB_EXIT": "3"}, reason: "exit status 3"},
		"no JSON and no error":         {message: jargon, env: map[string]string{"STUB_JSON": ""}, reason: "not JSON"},
		"no CLI":                       {message: jargon, env: map[string]string{"CLAUDE_CODE_EXECPATH": "", "PATH": ""}, reason: "claude"},
		"an answer, not a translation": {message: jargon, result: "Sure, done.", reason: "words"},
		"a lost link":                  {message: linked, result: plain, reason: "https://example.com/a/b"},
		"a lost block":                 {message: fenced, result: plain, reason: "code block 1"},
		"a repeated block":             {message: fenced, result: plain + "\n⟦block 1⟧\n⟦block 1⟧", reason: "left out code"},
		"an invented block":            {message: jargon + "\n\n> ```\n> make all\n> ```", result: plain + "\n\n⟦block 1⟧", reason: "left out code"},
	} {
		t.Run(name, func(t *testing.T) {
			stub(t, c.result, c.failed)
			for k, v := range c.env {
				t.Setenv(k, v)
			}
			got := flush(t, transcript(t, defaultFrom), 0, true, c.message)
			assert.True(t, got.Whole)
			assert.Equal(t, c.message, got.Text)
			assert.Contains(t, got.Note, "> Not translated: ")
			assert.Contains(t, got.Note, c.reason)
		})
	}
}

// The CLI kills a hook that runs too long, and drops the held text with it.
func TestASlowCallEndsBeforeTheHookIsKilled(t *testing.T) {
	stub(t, plain, false)
	t.Setenv("STUB_SLEEP", "30")
	begun := time.Now()
	_, err := ask(jargon, 200*time.Millisecond)
	assert.Less(t, time.Since(begun), 10*time.Second)
	assert.ErrorContains(t, err, "took longer than")
}

func TestCodeBlocksComeBackAsWritten(t *testing.T) {
	block := testCodeBlocksComeBackAsWrittenMd
	open := "~~~\nnever closed"
	message := jargon + "\n\n" + block + "\n\nmore\n\n" + open
	seen := stub(t, plain+"\n\n   ⟦block 1⟧\n\nMore.\n\n⟦block 2⟧", false)
	got, err := Text(message)
	require.NoError(t, err)
	assert.Equal(t, plain+"\n\n"+block+"\n\nMore.\n\n"+open, got)

	call, err := os.ReadFile(seen)
	require.NoError(t, err)
	assert.NotContains(t, string(call), "exit 1")
}

func TestSweepTakesOnlyOldState(t *testing.T) {
	stub(t, plain, false)
	require.NoError(t, hold(filepath.Join(stateDir(), "message-old"), 0, "x"))
	require.NoError(t, hold(filepath.Join(stateDir(), "message-new"), 0, "x"))
	past := time.Now().Add(-48 * time.Hour)
	require.NoError(t, os.Chtimes(filepath.Join(stateDir(), "message-old"), past, past))
	sweep()
	assert.False(t, exists(filepath.Join(stateDir(), "message-old")))
	assert.True(t, exists(filepath.Join(stateDir(), "message-new")))
}

//go:embed testdata/test-a-failure-shows-the-original-and-the-reason.md
var testAFailureShowsTheOriginalAndTheReasonMd string

//go:embed testdata/test-code-blocks-come-back-as-written.md
var testCodeBlocksComeBackAsWrittenMd string
