// Auto mode refuses a call whose input a hook changed, and the model must send
// the whole changed call again. This file answers a rewrite in a form that
// costs no such resend.

package cmd

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strings"
)

// textField names the field a write repair may change, per tool.
var textField = map[string]string{"Write": "content", "Edit": "new_string"}

// fullValueCap is the longest new value a refusal quotes whole. A longer value is quoted as the span that changed.
const fullValueCap = 400

// toolUseID is the shape of an ID that is safe as a file name.
var toolUseID = regexp.MustCompile(`^[A-Za-z0-9_-]{1,128}$`)

// callInfo is the part of a PreToolUse or PostToolUse payload this file reads.
type callInfo struct {
	Cwd            string `json:"cwd"`
	SessionID      string `json:"session_id"`
	PermissionMode string `json:"permission_mode"`
	ToolName       string `json:"tool_name"`
	ToolUseID      string `json:"tool_use_id"`
}

// deferredRepair is the repair of one write, kept between PreToolUse and
// PostToolUse.
type deferredRepair struct {
	Tool       string `json:"tool"`
	Path       string `json:"path"`
	Original   string `json:"original"`
	Repaired   string `json:"repaired"`
	ReplaceAll bool   `json:"replace_all"`
}

// inAutoMode answers the rewrite for auto mode. Outside auto mode the rewrite
// goes out as it is, because no other mode refuses it.
//
// No answer in auto mode carries updatedInput, so auto mode never refuses the
// call for a change:
//   - A write repair that changes only the written text lets the write run.
//     PostToolUse then puts the repair on disk.
//   - A rewrite that the run itself covers, or that changes only the form of
//     a call, lets the call run as written, with a note for the next call.
//   - Any other rewrite becomes a refusal that quotes only what changed.
func inAutoMode(payload []byte, original, updated json.RawMessage, merged hookResult) hookResult {
	var call callInfo
	if json.Unmarshal(payload, &call) != nil || call.PermissionMode != "auto" {
		return merged
	}
	var before, after map[string]any
	if json.Unmarshal(original, &before) != nil || json.Unmarshal(updated, &after) != nil {
		return merged
	}
	if reflect.DeepEqual(before, after) {
		return withoutRewrite(merged, "")
	}
	if repair, ok := writeRepair(call.ToolName, before, after); ok {
		err := saveRepair(call, repair)
		if err == nil {
			return withoutRewrite(merged, "")
		}
		return withoutRewrite(merged, rewriteRefusal(call.ToolName, before, after)+
			fmt.Sprintf("\n(slopfix could not keep the repair for after the write: %v)", err))
	}
	if note, ok := passThrough(call, before, after); ok {
		return withNote(merged, note)
	}
	return withoutRewrite(merged, rewriteRefusal(call.ToolName, before, after))
}

// withNote lets the call run as written and tells the model what slopfix
// would have changed. An empty note says nothing.
func withNote(merged hookResult, note string) hookResult {
	out := withoutRewrite(merged, "")
	if note == "" {
		return out
	}
	decoded := decode(out.Stdout)
	if decoded == nil {
		decoded = map[string]any{}
	}
	spec, _ := decoded["hookSpecificOutput"].(map[string]any)
	if spec == nil {
		spec = map[string]any{"hookEventName": eventPreToolUse}
	}
	if prior, _ := spec["additionalContext"].(string); prior != "" {
		note = prior + "\n\n" + note
	}
	spec["additionalContext"] = note
	decoded["hookSpecificOutput"] = spec
	delete(decoded, "suppressOutput")
	out.Stdout = encode(decoded)
	return out
}

// withoutRewrite drops updatedInput from the answer. A non-empty reason makes
// the answer a refusal with that reason.
func withoutRewrite(merged hookResult, reason string) hookResult {
	out := decode(merged.Stdout)
	if out == nil {
		out = map[string]any{}
	}
	spec, _ := out["hookSpecificOutput"].(map[string]any)
	if spec == nil {
		spec = map[string]any{"hookEventName": eventPreToolUse}
	}
	delete(spec, "updatedInput")
	if reason != "" {
		spec["permissionDecision"] = "deny"
		spec["permissionDecisionReason"] = reason
		delete(out, "suppressOutput")
	}
	out["hookSpecificOutput"] = spec
	if len(spec) == 1 {
		delete(out, "hookSpecificOutput")
		delete(out, "suppressOutput")
	}
	if len(out) == 0 {
		merged.Stdout = ""
		return merged
	}
	merged.Stdout = encode(out)
	return merged
}

// writeRepair answers the repair when the rewrite changed only the text field
// of a Write or an Edit.
func writeRepair(tool string, before, after map[string]any) (deferredRepair, bool) {
	field, ok := textField[tool]
	if !ok {
		return deferredRepair{}, false
	}
	for _, key := range keysOf(before, after) {
		if key != field && !reflect.DeepEqual(before[key], after[key]) {
			return deferredRepair{}, false
		}
	}
	path, _ := before["file_path"].(string)
	from, okFrom := before[field].(string)
	to, okTo := after[field].(string)
	if path == "" || !okFrom || !okTo {
		return deferredRepair{}, false
	}
	if tool == "Edit" && from == "" {
		return deferredRepair{}, false
	}
	all, _ := before["replace_all"].(bool)
	return deferredRepair{Tool: tool, Path: path, Original: from, Repaired: to, ReplaceAll: all}, true
}

// rewriteRefusal says what changed, so the model can send the call again with it.
func rewriteRefusal(tool string, before, after map[string]any) string {
	var b strings.Builder
	fmt.Fprintf(&b, "slopfix changed this %s call. Auto mode refuses a call that a hook changed, so this call did not run. Send it again with this change:", tool)
	for _, key := range keysOf(before, after) {
		old, had := before[key]
		now, has := after[key]
		switch {
		case reflect.DeepEqual(old, now):
			continue
		case !has:
			fmt.Fprintf(&b, "\n- remove `%s`", key)
			continue
		case !had:
			fmt.Fprintf(&b, "\n- add `%s`: %s", key, quote(now))
			continue
		}
		oldText, okOld := old.(string)
		newText, okNew := now.(string)
		if okOld && okNew && len(newText) > fullValueCap {
			from, to := changedSpan(oldText, newText)
			fmt.Fprintf(&b, "\n- in `%s`, replace %q with %q", key, from, to)
			continue
		}
		fmt.Fprintf(&b, "\n- set `%s` to %s", key, quote(now))
	}
	return b.String()
}

// quote shows a value exactly, as JSON.
func quote(v any) string {
	var b strings.Builder
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return fmt.Sprint(v)
	}
	return strings.TrimSuffix(b.String(), "\n")
}

// changedSpan answers the part of old that differs from now, and what takes
// its place. The span runs from the first changed rune to the last.
func changedSpan(old, now string) (string, string) {
	a, b := []rune(old), []rune(now)
	start := 0
	for start < len(a) && start < len(b) && a[start] == b[start] {
		start++
	}
	endA, endB := len(a), len(b)
	for endA > start && endB > start && a[endA-1] == b[endB-1] {
		endA--
		endB--
	}
	return string(a[start:endA]), string(b[start:endB])
}

// keysOf answers the keys of both maps, sorted.
func keysOf(a, b map[string]any) []string {
	keys := slices.Concat(slices.Collect(maps.Keys(a)), slices.Collect(maps.Keys(b)))
	slices.Sort(keys)
	return slices.Compact(keys)
}

// repairDir is where the repairs of one session wait for PostToolUse.
func repairDir(session string) string {
	sum := sha256.Sum256([]byte(session))
	return filepath.Join(os.TempDir(), "slopfix-deferred", hex.EncodeToString(sum[:])[:16])
}

func saveRepair(call callInfo, repair deferredRepair) error {
	if !toolUseID.MatchString(call.ToolUseID) {
		return fmt.Errorf("the payload carries no usable tool_use_id (%q)", call.ToolUseID)
	}
	dir := repairDir(call.SessionID)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	data, err := json.Marshal(repair)
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dir, call.ToolUseID+".json"), data, 0o600)
}

// applyDeferred puts a kept repair on disk after the write ran. A repair that
// cannot go on disk is reported to the model, with the command that does it.
func applyDeferred(payload []byte) hookResult {
	var call callInfo
	if json.Unmarshal(payload, &call) != nil || !toolUseID.MatchString(call.ToolUseID) {
		return hookResult{}
	}
	file := filepath.Join(repairDir(call.SessionID), call.ToolUseID+".json")
	data, err := os.ReadFile(file)
	if err != nil {
		return hookResult{}
	}
	_ = os.Remove(file)
	var repair deferredRepair
	if err := json.Unmarshal(data, &repair); err != nil {
		return postContext(fmt.Sprintf("slopfix lost the repair of this write (%v). Run `slopfix fix <file>` on the file you wrote.", err))
	}
	if err := putOnDisk(repair); err != nil {
		return postContext(fmt.Sprintf("slopfix did not put its repair into %s: %v. Run `slopfix fix %s` now.", repair.Path, err, repair.Path))
	}
	return hookResult{}
}

func putOnDisk(r deferredRepair) error {
	info, err := os.Stat(r.Path)
	if err != nil {
		return err
	}
	data, err := os.ReadFile(r.Path)
	if err != nil {
		return err
	}
	text := string(data)
	var next string
	switch r.Tool {
	case "Write":
		if text != r.Original {
			return fmt.Errorf("the file no longer holds what the Write wrote")
		}
		next = r.Repaired
	case "Edit":
		n := strings.Count(text, r.Original)
		switch {
		case n == 0:
			return fmt.Errorf("the file no longer holds the text the Edit wrote")
		case r.ReplaceAll:
			next = strings.ReplaceAll(text, r.Original, r.Repaired)
		case n > 1:
			return fmt.Errorf("the text the Edit wrote occurs %d times, so slopfix cannot tell which one to repair", n)
		default:
			next = strings.Replace(text, r.Original, r.Repaired, 1)
		}
	default:
		return fmt.Errorf("slopfix keeps no repair for a %s call", r.Tool)
	}
	return os.WriteFile(r.Path, []byte(next), info.Mode().Perm())
}

func postContext(text string) hookResult {
	return hookResult{Stdout: encode(map[string]any{
		"hookSpecificOutput": map[string]any{"hookEventName": eventPostToolUse, "additionalContext": text},
	})}
}
