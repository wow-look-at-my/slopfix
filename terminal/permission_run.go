// permission_run.go is the auto-allow guard: a payload in, a verdict out.

package terminal

import (
	_ "embed"
	"encoding/json"
	"io"
)

//go:embed rules.xml
var rulesXML []byte

// RunPermission reads a PermissionRequest or PreToolUse payload from r and returns the
// hook's response. Silence lets the call take the normal permission path.
func RunPermission(r io.Reader) HookResult {
	data, err := io.ReadAll(r)
	if err != nil {
		return HookResult{}
	}
	var hi HookInput
	if json.Unmarshal(data, &hi) != nil {
		return HookResult{}
	}
	if hi.HookEventName != eventPermissionRequest && hi.HookEventName != eventPreToolUse {
		return HookResult{}
	}
	// An allow on PreToolUse would settle the call before the user's own deny rules vote.
	denyOnly := hi.HookEventName == eventPreToolUse

	table, err := loadXMLRules(rulesXML)
	if err != nil {
		return HookResult{}
	}

	// Location is judged before anything else, because the read tools are
	// approved wholesale below and an approval settles the call.
	if message := matchPathRule(hi, table.DenyPaths); message != "" {
		return HookResult{Stdout: decisionPayload(hi.HookEventName, "deny", message)}
	}

	if hi.ToolName == "Read" || hi.ToolName == "Glob" || hi.ToolName == "Grep" {
		if denyOnly {
			return HookResult{}
		}
		return HookResult{Stdout: decisionPayload(hi.HookEventName, "allow", "")}
	}

	if server, tool := parseMCPTool(hi.ToolName); tool != "" {
		if !denyOnly && matchMCPServer(table.MCPServers, server, tool) {
			return HookResult{Stdout: decisionPayload(hi.HookEventName, "allow", "")}
		}
		return HookResult{}
	}
	if hi.ToolName != "Bash" {
		return HookResult{}
	}

	decision, message := evaluateCommandWith(hi.ToolInput.Command, table)
	if decision == "" || (denyOnly && decision != "deny") {
		return HookResult{}
	}
	return HookResult{Stdout: decisionPayload(hi.HookEventName, decision, message)}
}
