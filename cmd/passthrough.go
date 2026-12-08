// In auto mode a rewrite cannot reach the call. This file decides which
// rewrites may let the call run as Claude wrote it.

package cmd

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"

	"github.com/wow-look-at-my/go-containers/set"
	"github.com/wow-look-at-my/slopfix/bashclean"
	"github.com/wow-look-at-my/slopfix/noworkloss"
)

// formRules are the clean-bash rules that change only how a command shows its
// result. The command as written does the same work.
var formRules = set.Of(
	"devnull", "grep_json", "git_cd", "or_true", "grep", "stderr_merge",
	"tee", "sleep_cap", "narration_remove", "noop_remove", "pipefail",
)

// shimRules are the clean-bash rules that the plugin's PATH shims carry out when the command runs.
var shimRules = map[string]string{
	"rm_recycle":             "rm",
	"find_delete_recycle":    "find",
	"truncate_recycle":       "truncate",
	"git_rm_recycle":         "git",
	"docker_compose_restart": "docker",
}

// recycleRules hand their targets to recycler, so their shim needs it installed.
var recycleRules = set.Of("rm_recycle", "find_delete_recycle", "truncate_recycle", "git_rm_recycle")

// agentFields are the Agent and SendMessage fields whose change a note can
// carry to the next call.
var agentFields = map[string]set.Set[string]{
	"Agent":       set.Of("model", "run_in_background", "prompt"),
	"SendMessage": set.Of("message"),
}

// passThrough answers whether the call may run as written, and the tells the
// model what to write next time.
func passThrough(call callInfo, before, after map[string]any) (string, bool) {
	switch call.ToolName {
	case "Bash":
		return bashPassThrough(call, before, after)
	case "Agent", "SendMessage":
		for _, key := range keysOf(before, after) {
			if !reflect.DeepEqual(before[key], after[key]) && !agentFields[call.ToolName].Contains(key) {
				return "", false
			}
		}
		return nextTime(call.ToolName, before, after), true
	}
	return "", false
}

// bashPassThrough lets a command run when clean-bash alone changed it.
// Every rule that fired is a form rule or a rule a shim carries out.
func bashPassThrough(call callInfo, before, after map[string]any) (string, bool) {
	for _, key := range keysOf(before, after) {
		if key != "command" && !reflect.DeepEqual(before[key], after[key]) {
			return "", false
		}
	}
	command, _ := before["command"].(string)
	rewritten, _ := after["command"].(string)
	res := bashclean.TransformIn(command, call.Cwd)
	if res.Denied {
		return "", false
	}
	cleaned := command
	if res.Changed {
		cleaned = res.Command
	}
	if cleaned != rewritten {
		// no-work-loss changed the command too. Only its git add rewrite has a shim.
		if noworkloss.GitlinkDrop(cleaned, call.Cwd) != rewritten || !shimActive("git", false) {
			return "", false
		}
	}
	shimOnly := true
	for _, rule := range res.Rules {
		if tool, ok := shimRules[rule]; ok {
			if !shimActive(tool, recycleRules.Contains(rule)) {
				return "", false
			}
			continue
		}
		if !formRules.Contains(rule) {
			return "", false
		}
		shimOnly = false
	}
	if shimOnly {
		return "", true
	}
	return nextTime(call.ToolName, before, after), true
}

// shimActive answers whether the plugin's shim for tool is on the Bash PATH. A
// shim that recycles also needs recycler installed.
func shimActive(tool string, recycles bool) bool {
	root := os.Getenv("CLAUDE_PLUGIN_ROOT")
	if root == "" {
		return false
	}
	if info, err := os.Stat(filepath.Join(root, "bin", tool)); err != nil || info.Mode().Perm()&0o111 == 0 {
		return false
	}
	if !recycles {
		return true
	}
	_, err := exec.LookPath("recycler")
	return err == nil
}

// subagentRule is what the laziness guard tells a subagent in auto mode, where it cannot cut the sentences from the prompt.
const subagentRule = "slopfix: your prompt may ask whether to make a fix, or say that the user must grant one. Do not ask. Make the fix, then report it."

// subagentNote gives a subagent in auto mode the laziness rule as context.
func subagentNote(payload []byte) hookResult {
	var call callInfo
	if json.Unmarshal(payload, &call) != nil || call.PermissionMode != "auto" {
		return hookResult{}
	}
	return hookResult{Stdout: encode(map[string]any{
		"hookSpecificOutput": map[string]any{"hookEventName": eventSubagentStart, "additionalContext": subagentRule},
	})}
}

// nextTime is the note for a call that ran as written.
func nextTime(tool string, before, after map[string]any) string {
	lines := rewriteRefusal(tool, before, after)
	_, changes, _ := strings.Cut(lines, ":\n")
	return "slopfix: this " + tool + " call ran as you wrote it. Write the next one with this change:\n" + changes
}
