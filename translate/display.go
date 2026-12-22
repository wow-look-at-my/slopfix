// display.go collects a streamed message until it is whole.
//
// A cloud session sends the whole message in a single call. A terminal sends
// it in flushes, and the CLI can only append to what a flush showed. So each
// flush before the last shows nothing, and the last shows the whole message.
package translate

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/wow-look-at-my/slopfix/walktree"
)

const (
	// minWords spares a progress note. The turn waits for a translation, and a note is mostly names.
	minWords = 20
	// siblingWait bounds the wait for the flushes that run beside the last.
	siblingWait = 2 * time.Second
	// transcriptTail bounds the search for the model in a long transcript.
	transcriptTail = 4 << 20
)

type input struct {
	HookEventName  string `json:"hook_event_name"`
	SessionID      string `json:"session_id"`
	TranscriptPath string `json:"transcript_path"`
	Model          string `json:"model"`
	MessageID      string `json:"message_id"`
	Index          int    `json:"index"`
	Final          bool   `json:"final"`
	Delta          string `json:"delta"`
}

// Outcome says what a flush shows. The zero value leaves the flush alone.
type Outcome struct {
	// Hold shows nothing now. A later flush carries the text.
	Hold bool
	// Whole says that Text is everything the message still has to show.
	Whole bool
	Text  string
	// Note tells the reader why the text is not a translation.
	Note string
}

// Flush answers a MessageDisplay payload. Every failure shows the original text.
func Flush(payload []byte) Outcome {
	var in input
	if disabled() || json.Unmarshal(payload, &in) != nil || in.MessageID == "" {
		return Outcome{}
	}
	dir := filepath.Join(stateDir(), "message-"+key(in.MessageID))
	if !fromSource(in) && !exists(dir) {
		return Outcome{}
	}
	if !in.Final {
		if hold(dir, in.Index, in.Delta) != nil {
			return Outcome{}
		}
		return Outcome{Hold: true}
	}
	text := collect(dir, in.Index) + in.Delta
	os.RemoveAll(dir)
	sweep()
	if prose, _ := maskBlocks(text); words(prose) < minWords {
		return Outcome{Whole: true, Text: text}
	}
	translated, err := Text(text)
	if err != nil {
		return Outcome{Whole: true, Text: text, Note: "\n\n> Not translated: " + err.Error()}
	}
	return Outcome{Whole: true, Text: translated}
}

// Remember keeps the model that a SessionStart payload names. The first message
// of a session arrives before the transcript names a model.
func Remember(payload []byte) {
	var in input
	if disabled() || json.Unmarshal(payload, &in) != nil || in.Model == "" || in.SessionID == "" {
		return
	}
	if os.MkdirAll(stateDir(), 0o700) == nil {
		os.WriteFile(modelFile(in.SessionID), []byte(in.Model), 0o600)
	}
}

// fromSource reports whether the model that speaks is the one to translate.
func fromSource(in input) bool {
	model := transcriptModel(in.TranscriptPath)
	if model == "" {
		saved, _ := os.ReadFile(modelFile(in.SessionID))
		model = string(saved)
	}
	return model != "" && strings.HasPrefix(model, setting(fromEnv, defaultFrom))
}

// transcriptModel answers the model of the newest assistant message. The CLI
// writes some messages itself, under a name in angle brackets.
func transcriptModel(path string) string {
	f, err := os.Open(path)
	if err != nil {
		return ""
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return ""
	}
	start := max(0, st.Size()-transcriptTail)
	tail := make([]byte, st.Size()-start)
	n, _ := f.ReadAt(tail, start)
	lines := bytes.Split(tail[:n], []byte("\n"))
	for i := len(lines) - 1; i >= 0; i-- {
		var entry struct {
			Type    string `json:"type"`
			Message struct {
				Model string `json:"model"`
			} `json:"message"`
		}
		if json.Unmarshal(lines[i], &entry) != nil || entry.Type != "assistant" {
			continue
		}
		if model := entry.Message.Model; model != "" && !strings.HasPrefix(model, "<") {
			return model
		}
	}
	return ""
}

func stateDir() string { return filepath.Join(os.TempDir(), "slopfix-translate") }

func modelFile(sessionID string) string { return filepath.Join(stateDir(), "model-"+key(sessionID)) }

// key makes a file name from an id, which is never trusted into a path.
func key(id string) string {
	sum := sha256.Sum256([]byte(id))
	return hex.EncodeToString(sum[:8])
}

func exists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

// hold stores a flush. The rename means that a reader never sees half of it.
func hold(dir string, index int, delta string) error {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	path := filepath.Join(dir, strconv.Itoa(index))
	if err := os.WriteFile(path+".tmp", []byte(delta), 0o600); err != nil {
		return err
	}
	return os.Rename(path+".tmp", path)
}

// collect joins the held flushes before the last. A flush that never arrives
// was not held, so the CLI already shows it.
func collect(dir string, last int) string {
	deadline := time.Now().Add(siblingWait)
	var text strings.Builder
	for i := range last {
		path := filepath.Join(dir, strconv.Itoa(i))
		for !exists(path) && time.Now().Before(deadline) {
			time.Sleep(20 * time.Millisecond)
		}
		piece, _ := os.ReadFile(path)
		text.Write(piece)
	}
	return text.String()
}

// sweep removes what a dead session left behind.
func sweep() {
	entries, err := walktree.List(stateDir())
	if err != nil {
		return
	}
	for _, entry := range entries {
		info, err := entry.Info()
		if err == nil && time.Since(info.ModTime()) > 24*time.Hour {
			os.RemoveAll(filepath.Join(stateDir(), entry.Name()))
		}
	}
}
