# clean-bash

`clean-bash` rewrites a Bash command rather than refusing it, wherever a rewrite exists. The rules run on the parse tree to a fixed point. An unparseable command passes through. A rewrite is silent: it emits only the new input and `suppressOutput: true`. A visible message gives the model something to blame. A denial carries a reason.

Without one, the model retries forever. `CLEANUP_BASH_CMDS_LOG=/path` logs each rewrite and each deny.

And `toolchain_capture` for `go-toolchain` inside a substitution.

`readplan.go` maps one plain read onto Read calls, and `check read-plan` prints that mapping for one command.

- `devnull` removes `2>/dev/null` in any spelling. It matches a parsed redirect. A `12>/dev/null` thus stays.
- Delete-then-Write is the loophole around the Write refusal.
- `git_rm_recycle` writes `git rm` as `git rm --cached` and then `recycler trash` on the same paths, inside each `-C` directory. A dry run passes through.
- `tee` turns a trailing stdout redirect on the last statement into `| tee file`.
- `toolchain_output` strips every pipe stage or stdout redirect from `go-toolchain`.
- `docker_compose_restart` and `gh_wait_ci` come from the `<rewrite>` entries of `autoallow/rules.xml`. A new command rewrite goes there, with its examples. The refusal texts are the `<refusal>` entries of the same file. See [auto-allow](auto-allow.md).
- A fixed head and tail of each file decide, not the extension. JSON Lines prints each matching record. A document prints `.path = value` for each matching leaf. An unknown flag or a non-JSON operand leaves the grep alone. `bashclean/grepjson.xml` holds the programs, their flags, the fixtures and the tests beside each entry.
- `sleep_cap` writes `sleep 3` for any sleep past `3` seconds or not literal.
- `narration_remove` drops an `echo` or a `printf` of constant text that reaches the terminal from its list or chain. In a pipeline, or where its status decides a condition, it becomes `:`. A command whose only work is narration stays as written.
- `noop_remove` drops a bare `true` or `:` from a list or chain that does real work. A no-op stays where nothing else runs, as a pipeline stage. Those stays are as the last statement of a nested list, and before a read of `$?`. A `false` stays, because it fails the list.
- `pipefail` injects `set -o pipefail` when the command has a pipe. A `tee` then never masks a failure. A command with no pipe stays one command, so a permission rule still matches it.
