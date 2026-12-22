# terminal

The `terminal` package reads, judges and rewrites the commands a session runs. `segment.go` flattens a command into the units that execute. `wrappers.go` finds the program behind a `sudo` or an `xargs`. The `auto-allow` and `clean-bash` guards live here. `no-work-loss` and `busy-poll` read commands through this package and keep their own verdicts.

The parser reads bash. A PowerShell or zsh command that does not parse as bash passes through both guards.

## The tables

Each table sits beside an XSD that documents its attributes, and each is checked at start-up. Change a table, not the Go code. Do this unless the answer needs the disk, the working directory or the text of a script.

- `rules.xml` says which command may run, and which command becomes another one.
- `programs.xml` says how to read a command. It names the wrappers, the shells, the interpreters, the formatters, and the flag or operand that names a file each program writes. It also holds the git verbs that write or lose content, and the commands that only read a state.
- `grepjson.xml` maps a grep over JSON onto `jq`.

`<program name="sort" valueFlags="-o,-k"><write file="-o"/></program>` says that the value of `-o` is a file `sort` writes. A flag that takes the next word belongs in `valueFlags`, or its value reads as an operand.

## auto-allow

The `auto-allow` guard approves read-only work and refuses a program this environment does not run. The table is `terminal/rules.xml`, embedded and checked by `rules.xsd`. MCP trust is per SERVER, not per tool-name pattern.

A rule with `wholeCommand="true"` refuses only a command that runs nothing else. A list that holds real work is never refused for a no-op inside it, because clean-bash repairs that list. A `while` loop on a bare `true` or `:` waits like `until`, and the `until` rule refuses it.

The binary is registered on PermissionRequest and PreToolUse. In `cli.js` (checked at `2.1.220`), `createCanUseTool` evaluates the rules first. PermissionRequest hooks run only on the "ask" path. `defaultMode: "auto"` answers first. A deny that rides PermissionRequest thus never fires in auto mode.

PreToolUse fires before the permission pipeline, whatever its outcome. A deny there stops the tool. The reason reaches the model as an error result. Deny therefore rides PreToolUse. Allow rides PermissionRequest, where it never outranks the user. `denyOnly` in `permission_run.go` drops every non-deny verdict on PreToolUse.

The events want different output objects. `decisionPayload` therefore branches on the event. The verdict comes from `tool_input` alone. A call judged on both events is therefore harmless.

`rules.xml` has no `<mcpServer name="Claude_Code_Remote">` block, on purpose. Do not add one. The CCR proxy answers a call with `-32003` ("needs_approval"). The client then shows an approval card and runs the hooks beside it. A hook allow calls `cancelRequest`, which kills the card and the listener that a human click resolves through. The single retry carries no grant.

The model then sees `MCP error -32003: MCP tool call requires approval`.

Nothing else automates the click. The retry hands `canUseTool` a prebuilt `ask` decision. No rule, mode or classifier runs. `extraAllowedTools` does not exist in the bundle. `serverApprovalWatch` is the shape of a real upstream fix. `anthropics/claude-code#81362` tracks it.

Without `send_later`, use the `/loop` skill. Watch a pull request with `mcp__github__subscribe_pr_activity`.

### The table as a library

`terminal.Allowed(argv)` judges one simple command against the shipped table, and `terminal.AllowedMCP(server, tool)` judges one MCP tool. A program with a permission chain of its own calls them, so it allows exactly what these sessions allow. `simple-llm-harness` does. A deny or ask rule that matches makes `Allowed` false, and so does a process rule that names the program. A `wholeCommand` rule judges a whole command line, so `Allowed` leaves it out.

### Rewrites

A `<rewrite>` in a rule turns that command into another one. `clean-bash` applies it before `auto-allow` runs. The verdict is for the new command. `rules.xsd` documents each attribute. The `<example>` children are its tests.

A rewrite must cover the whole command. A flag that no list names leaves the command alone, because that flag can change the question. The verdict of the rule then says which command to run. A rewrite that loses JSON output also leaves a command alone when a pipe or a substitution reads it.

```xml
<rule name="checks" denyWithMessage="Read CI through gh wait-ci: gh wait-ci checks">
	<rewrite rule="gh_wait_ci" to="gh wait-ci checks refs/pull/{1}/head"
	         operand="([0-9]+)" keep="-R=,--repo=" json="--json=,--jq=">
		<example cmd="gh pr checks 42" becomes="gh wait-ci checks refs/pull/42/head"/>
	</rewrite>
</rule>
```

### Rule attributes the engine reads

- A denied or required flag of a single letter also matches inside a cluster: `sort -uo out` carries `-o`, and `tar -tzf` carries `-t`.
- A required flag admits a command to the other checks. It does not skip them: `tar -t -x` still extracts.
- A rule with subcommands skips the leading flags it allows. The next word must then be one of its subcommands. `git -C dir log` reaches `log`. `git remote -v add x` does not fall through to the `-v` that `remote` allows alone.
- `maxPositionals` caps the operands. The second operand of `uniq` is a file it writes.

## clean-bash

`clean-bash` rewrites a Bash command rather than refusing it, wherever a rewrite exists. The rules run on the parse tree to a fixed point. An unparseable command passes through. A rewrite is silent: it emits only the new input and `suppressOutput: true`. A visible message gives the model something to blame. A denial carries a reason.

Without one, the model retries forever. `CLEANUP_BASH_CMDS_LOG=/path` logs each rewrite and each deny.

And `toolchain_capture` for `go-toolchain` inside a substitution.

`readplan.go` maps one plain read onto Read calls, and `check read-plan` prints that mapping for one command.

- `devnull` removes `2>/dev/null` in any spelling. It matches a parsed redirect. A `12>/dev/null` thus stays.
- Delete-then-Write is the loophole around the Write refusal.
- `git_rm_recycle` writes `git rm` as `git rm --cached` and then `recycler trash` on the same paths, inside each `-C` directory. A dry run passes through.
- `tee` turns a trailing stdout redirect on the last statement into `| tee file`.
- `toolchain_output` strips every pipe stage or stdout redirect from `go-toolchain`.
- `docker_compose_restart` and `gh_wait_ci` come from the `<rewrite>` entries of `terminal/rules.xml`. A new command rewrite goes there, with its examples. The refusal texts are the `<refusal>` entries of the same file.
- A fixed head and tail of each file decide, not the extension. JSON Lines prints each matching record. A document prints `.path = value` for each matching leaf. An unknown flag or a non-JSON operand leaves the grep alone. `terminal/grepjson.xml` holds the programs, their flags, the fixtures and the tests beside each entry.
- `sleep_cap` writes `sleep 3` for any sleep past `3` seconds or not literal.
- `narration_remove` drops an `echo` or a `printf` of constant text that reaches the terminal from its list or chain. In a pipeline, or where its status decides a condition, it becomes `:`. A command whose only work is narration stays as written.
- `noop_remove` drops a bare `true` or `:` from a list or chain that does real work. A no-op stays where nothing else runs, as a pipeline stage. Those stays are as the last statement of a nested list, and before a read of `$?`. A `false` stays, because it fails the list.
- `pipefail` injects `set -o pipefail` when the command has a pipe. A `tee` then never masks a failure. A command with no pipe stays one command, so a permission rule still matches it.
