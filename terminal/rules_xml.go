// A <rule> matches the command as written or the resolved process name.

package terminal

import (
	"encoding/xml"
	"fmt"
	"strings"

	"github.com/wow-look-at-my/slopfix/table"
)

// XML parsing types

type xmlTest struct {
	Command  string `xml:"cmd,attr"`
	Expected string `xml:"expect,attr"`
}

// A <rule> matches the command as written or the resolved process name. The
// section gives a rule its meaning: an identical node denies under <deny>.
type xmlRules struct {
	XMLName    xml.Name       `xml:"rules"`
	Tests      []xmlTest      `xml:"test"`
	Allow      xmlSection     `xml:"allow"`
	Ask        xmlSection     `xml:"ask"`
	Deny       xmlSection     `xml:"deny"`
	MCPServers []xmlMCPServer `xml:"mcpServer"`
	DenyPaths  []xmlPath      `xml:"denyPath"`
	Refusals   []xmlRefusal   `xml:"refusal"`
}

// xmlRefusal words a refusal that clean-bash decides in code.
type xmlRefusal struct {
	Rule string `xml:"rule,attr"`
	Text string `xml:",chardata"`
}

// A denied tree is named here and refused for every tool that reaches it.
type xmlPath struct {
	Prefix  string `xml:"prefix,attr"`
	Message string `xml:",chardata"`
}

type xmlSection struct {
	Rules []xmlCommand `xml:"rule"`
}

type xmlMCPServer struct {
	Name  string   `xml:"name,attr"`
	Tools []string `xml:"tool"`
}

type xmlCommand struct {
	Name        string `xml:"name,attr"`
	Description string `xml:"description,attr,omitempty"`

	// The resolved process name: basename, wrappers stripped, version ignored.
	Command string `xml:"command,attr,omitempty"`
	// Narrows Process to an invocation handed a script, sparing `node file.js`.
	InlineScript    bool   `xml:"inlineScript,attr,omitempty"`
	WholeCommand    bool   `xml:"wholeCommand,attr,omitempty"`
	Message         string `xml:"message,attr,omitempty"`

	AllowedFlagsAttr   string          `xml:"allowedFlags,attr,omitempty"`
	DenyWithMessage    string          `xml:"denyWithMessage,attr,omitempty"`
	HelpAlwaysAllowed  bool            `xml:"helpAlwaysAllowed,attr,omitempty"`
	BareOnly           bool            `xml:"bareOnly,attr,omitempty"`
	MaxPositionals     *int            `xml:"maxPositionals,attr,omitempty"`
	Tests              []xmlTest       `xml:"test"`
	Rewrites           []xmlRewrite    `xml:"rewrite"`
	AllowedFlags       *xmlFlagList    `xml:"allowedFlags"`
	DeniedFlags        *xmlFlagList    `xml:"deniedFlags"`
	ExecFlags          *xmlFlagList    `xml:"execFlags"`
	RequiredFlags      *xmlFlagList    `xml:"requiredFlags"`
	FlagsWithValue     *xmlFlagList    `xml:"flagsWithValue"`
	DenyArgSubstrings  *xmlStringList  `xml:"denyArgSubstrings"`
	Refusals           []xmlRefuse     `xml:"refuse"`
	AllowedArgPrefixes *xmlStringList  `xml:"allowedArgPrefixes"`
	RequireFlagValue   *xmlRequireFlag `xml:"requireFlagValue"`
	Subcommands        []xmlCommand    `xml:"rule"`
}

type xmlFlagList struct {
	Flags []xmlFlag `xml:"flag"`
}

type xmlFlag struct {
	Name string `xml:"name,attr"`
}

type xmlStringList struct {
	Values []string `xml:"value"`
}

// xmlRefuse denies a command outright. denyArgSubstrings above only unmatches
// the rule.
type xmlRefuse struct {
	Message       string        `xml:"message,attr"`
	Flags         []xmlFlag     `xml:"flag"`
	FlagValue     *xmlFlagValue `xml:"flagValue"`
	ArgPrefixes   []string      `xml:"argPrefix"`
	ArgSubstrings []string      `xml:"argSubstring"`
}

type xmlFlagValue struct {
	Flags  []xmlFlag `xml:"flag"`
	Values []string  `xml:"value"`
}

type xmlRequireFlag struct {
	Default string    `xml:"default,attr"`
	Flags   []xmlFlag `xml:"flag"`
	Allowed []string  `xml:"allowed"`
}

func loadXMLRules(data []byte) (Rules, error) {
	var xr xmlRules
	if err := xml.Unmarshal(table.Readable(data), &xr); err != nil {
		return Rules{}, err
	}
	var r Rules
	// Command rules keep their per-section list; process rules are collected
	// separately because they are answered by walking the parse tree, not by
	// matching argv.
	for _, section := range []struct {
		rules    []xmlCommand
		commands *[]CommandNode
		procs    *[]CommandRule
		behavior string
	}{
		{xr.Allow.Rules, &r.Allow, &r.AllowCommands, "allow"},
		{xr.Ask.Rules, &r.Ask, &r.AskCommands, "ask"},
		{xr.Deny.Rules, &r.Deny, &r.DenyCommands, "deny"},
	} {
		for _, xc := range section.rules {
			if xc.Command != "" {
				if p, _ := ProgramNamed(strings.ToLower(xc.Command)); xc.InlineScript && len(p.EvalFlags) == 0 {
					return Rules{}, fmt.Errorf("the inlineScript rule for %s needs its evalFlags in programs.xml", xc.Command)
				}
				*section.procs = append(*section.procs, convertXMLProcess(xc, section.behavior))
				continue
			}
			*section.commands = append(*section.commands, convertXMLCommand(xc))
			rewrites, err := collectRewrites(xc, nil)
			if err != nil {
				return Rules{}, err
			}
			r.Rewrites = append(r.Rewrites, rewrites...)
		}
	}
	r.RefusalTexts = make(map[string]string, len(xr.Refusals))
	for _, x := range xr.Refusals {
		r.RefusalTexts[x.Rule] = strings.TrimSpace(x.Text)
	}
	for _, p := range xr.DenyPaths {
		r.DenyPaths = append(r.DenyPaths, PathRule{
			Prefix:  strings.TrimSpace(p.Prefix),
			Message: strings.TrimSpace(p.Message),
		})
	}
	if len(xr.MCPServers) > 0 {
		r.MCPServers = make(map[string][]string, len(xr.MCPServers))
		for _, s := range xr.MCPServers {
			r.MCPServers[s.Name] = s.Tools
		}
	}
	return r, nil
}

// convertXMLProcess takes the flags that carry a script from programs.xml.
func convertXMLProcess(xc xmlCommand, behavior string) CommandRule {
	program, _ := ProgramNamed(strings.ToLower(xc.Command))
	return CommandRule{
		Name:            xc.Command,
		Behavior:        behavior,
		Message:         xc.Message,
		InlineOnly:      xc.InlineScript,
		WholeOnly:       xc.WholeCommand,
		EvalFlags:       program.EvalFlags,
		EvalSubcommands: program.EvalSubcommands,
	}
}

func splitList(s string) []string {
	var out []string
	for _, part := range strings.Split(s, ",") {
		if part = strings.TrimSpace(part); part != "" {
			out = append(out, part)
		}
	}
	return out
}

func convertXMLCommand(xc xmlCommand) CommandNode {
	node := CommandNode{
		Description:       xc.Description,
		DenyWithMessage:   xc.DenyWithMessage,
		HelpAlwaysAllowed: xc.HelpAlwaysAllowed,
		BareOnly:          xc.BareOnly,
		MaxPositionals:    xc.MaxPositionals,
	}

	names := strings.Split(xc.Name, ",")
	if len(names) == 1 {
		node.Name = names[0]
	} else {
		ifaces := make([]interface{}, len(names))
		for i, n := range names {
			ifaces[i] = strings.TrimSpace(n)
		}
		node.Name = ifaces
	}

	if xc.AllowedFlagsAttr == "*" {
		node.AllowedFlags = "*"
	} else if xc.AllowedFlags != nil {
		flags := make([]interface{}, len(xc.AllowedFlags.Flags))
		for i, f := range xc.AllowedFlags.Flags {
			flags[i] = f.Name
		}
		node.AllowedFlags = flags
	}

	node.DeniedFlags = xmlFlagNames(xc.DeniedFlags)
	node.ExecFlags = xmlFlagNames(xc.ExecFlags)
	node.RequiredFlags = xmlFlagNames(xc.RequiredFlags)
	node.FlagsWithValue = xmlFlagNames(xc.FlagsWithValue)

	if xc.DenyArgSubstrings != nil {
		node.DenyArgSubstrings = xc.DenyArgSubstrings.Values
	}

	for _, xr := range xc.Refusals {
		r := Refusal{
			Message:       xr.Message,
			Flags:         flagNames(xr.Flags),
			ArgPrefixes:   xr.ArgPrefixes,
			ArgSubstrings: xr.ArgSubstrings,
		}
		if xr.FlagValue != nil {
			r.FlagValue = &FlagValue{Flags: flagNames(xr.FlagValue.Flags), Values: xr.FlagValue.Values}
		}
		node.Refusals = append(node.Refusals, r)
	}

	if xc.AllowedArgPrefixes != nil {
		node.AllowedArgPrefixes = xc.AllowedArgPrefixes.Values
	}

	if xc.RequireFlagValue != nil {
		rfv := &RequireFlagRule{
			Default: xc.RequireFlagValue.Default,
			Allowed: xc.RequireFlagValue.Allowed,
		}
		for _, f := range xc.RequireFlagValue.Flags {
			rfv.Flags = append(rfv.Flags, f.Name)
		}
		node.RequireFlagValue = rfv
	}

	for _, xs := range xc.Subcommands {
		node.Subcommands = append(node.Subcommands, convertXMLCommand(xs))
	}

	return node
}

func xmlFlagNames(fl *xmlFlagList) []string {
	if fl == nil {
		return nil
	}
	return flagNames(fl.Flags)
}

func flagNames(flags []xmlFlag) []string {
	names := make([]string, len(flags))
	for i, f := range flags {
		names[i] = f.Name
	}
	return names
}
