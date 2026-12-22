// display.go composes what the reader sees of a message.

package cmd

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/wow-look-at-my/slopfix/translate"
	"github.com/wow-look-at-my/slopfix/twelvehour"
)

const (
	// twelveHourGuard runs over what the other display guards answered, so its rewrite and theirs both reach the reader.
	twelveHourGuard = "twelve-hour"
	// translateGuard runs before the other display guards, so each of them reads the text the reader gets.
	translateGuard = "translate"
)

// rememberModel serves the translate guard on SessionStart. messageDisplay serves it on MessageDisplay.
func rememberModel(payload []byte, _ writeSelection) hookResult {
	if eventOf(payload) == eventSessionStart {
		translate.Remember(payload)
	}
	return hookResult{}
}

func serves(serving []guard, name string) bool {
	return slices.ContainsFunc(serving, func(g guard) bool { return g.name == name })
}

// messageDisplay composes what the reader sees. A guard that rewrites the
// text replaces the base. A guard that appends a note adds its note.
func messageDisplay(payload []byte, serving []guard, write writeSelection) hookResult {
	var translated translate.Outcome
	if serves(serving, translateGuard) {
		translated = translate.Flush(payload)
	}
	if translated.Hold {
		return shown("", nil)
	}
	if translated.Whole {
		payload = wholeMessage(payload, translated.Text)
	}

	var in struct {
		Delta     string `json:"delta"`
		MessageID string `json:"message_id"`
		Final     bool   `json:"final"`
	}
	if json.Unmarshal(payload, &in) != nil {
		return hookResult{}
	}
	base := in.Delta
	var notes, stderr []string
	if translated.Note != "" {
		notes = append(notes, translated.Note)
	}
	for _, g := range serving {
		res := g.run(payload, write)
		if res.Stderr != "" {
			stderr = append(stderr, res.Stderr)
		}
		spec, _ := decode(res.Stdout)["hookSpecificOutput"].(map[string]any)
		content, _ := spec["displayContent"].(string)
		if content == "" {
			continue
		}
		if note, ok := strings.CutPrefix(content, in.Delta); ok {
			notes = append(notes, note)
			continue
		}
		base = content
	}
	if serves(serving, twelveHourGuard) {
		fences := filepath.Join(os.TempDir(), "slopfix-display-fences")
		rewritten, err := twelvehour.Message(fences, in.MessageID, base, in.Final, time.Now())
		base = rewritten
		if err != nil {
			stderr = append(stderr, err.Error()+"\n")
		}
	}
	if base == in.Delta && len(notes) == 0 && !translated.Whole {
		return hookResult{Stderr: strings.Join(stderr, "")}
	}
	return shown(base+strings.Join(notes, ""), stderr)
}

// shown answers the event with the text to put on screen. An empty text shows nothing.
func shown(text string, stderr []string) hookResult {
	return hookResult{
		Stdout: encode(map[string]any{"hookSpecificOutput": map[string]any{
			"hookEventName":  eventMessageDisplay,
			"displayContent": text,
		}}),
		Stderr: strings.Join(stderr, ""),
	}
}

// wholeMessage answers the payload of a message that arrived in a single flush with this text.
func wholeMessage(payload []byte, text string) []byte {
	var envelope map[string]any
	if json.Unmarshal(payload, &envelope) != nil {
		return payload
	}
	envelope["delta"] = text
	envelope["index"] = 0
	envelope["final"] = true
	return []byte(encode(envelope))
}
