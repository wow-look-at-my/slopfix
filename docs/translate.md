# translate: a whole message in another model's words

The `translate` guard shows each message from Claude Opus 5.6 as plain English that another model writes. It changes the screen only. The transcript and the next request keep the original, so the speaking model never learns that its words changed.

| Variable | Default | Meaning |
|---|---|---|
| `SLOPFIX_TRANSLATE` | on | `0` turns the guard off |
| `SLOPFIX_TRANSLATE_FROM` | `claude-opus-5-6` | The model to translate, as a prefix of its ID |
| `SLOPFIX_TRANSLATE_MODEL` | `claude-sonnet-5-6` | The model that writes the translation |

## Why it is a guard here and not a plugin

Claude Code sends the original text to every `MessageDisplay` hook at the same time. The last hook to finish decides the screen. A translator in its own plugin finishes last, and the links and notes of slopfix disappear. In this process, `translate` runs first and every other display guard reads its text.

## The call

The guard runs `claude -p` with the login of the session. It needs no key. The call has no tools, no settings and no saved session. `translate/prompt.txt` holds the instructions. The binary is `CLAUDE_CODE_EXECPATH`, or `claude` on `PATH`.

Fenced code never reaches the translator. A token line stands in for each block, and the guard puts the block back. The guard refuses an answer that lost a block or a link, or that is much shorter than the message. It then shows the original with a `Not translated` note that names the reason. A timeout and a failed call do the same.

## What it costs

- The turn waits for the translation. A message of `400` words took about `8` seconds with Sonnet 5.6. A message of fewer than `minWords` words stays as it is, so most progress notes cost nothing.
- `callTimeout` must stay under the timeout that the plugin manifest gives the hook. Claude Code drops the answer of a hook that it kills.

## Where the message comes from

A script that runs `claude -p` parses the text that the hook changes. Claude Code sets `CLAUDE_CODE_SESSION_ATTENDED` to `0` for the hooks of such a session. The guard does nothing there.

A cloud session sends a whole message in a single call. A terminal sends it in flushes, and Claude Code can only append to the text of an earlier flush. The guard therefore shows nothing until the last flush. It keeps each flush in the temp directory until then.

The payload names no model. The guard reads the model that the transcript names last. An assistant message names its model. For the first message of a session, Claude Code has already written an attachment of type `model`.
