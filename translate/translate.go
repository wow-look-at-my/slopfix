// Package translate rewrites a whole message from one model into plain English
// that another model writes. It changes the screen only. The transcript and the
// next request keep the text as the model wrote it.
package translate

import (
	"bytes"
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"regexp"
	"strings"
	"time"
)

//go:embed prompt.txt
var systemPrompt string

const (
	// switchEnv turns the guard off. The child process gets it, so a translation never translates itself.
	switchEnv = "SLOPFIX_TRANSLATE"
	// fromEnv names the model whose messages are translated, matched as a prefix.
	fromEnv     = "SLOPFIX_TRANSLATE_FROM"
	defaultFrom = "claude-opus-5-6"
	// modelEnv names the model that writes the translation.
	modelEnv     = "SLOPFIX_TRANSLATE_MODEL"
	defaultModel = "claude-sonnet-5-6"
)

// callTimeout must stay under the timeout the plugin manifest gives the hook.
const callTimeout = 20 * time.Second

func disabled() bool {
	switch os.Getenv(switchEnv) {
	case "0", "false", "no", "off":
		return true
	}
	return false
}

func setting(name, fallback string) string {
	if value := os.Getenv(name); value != "" {
		return value
	}
	return fallback
}

// Text answers the translation of a message. An error means that the caller
// must show the text it already has.
func Text(message string) (string, error) {
	masked, blocks := maskBlocks(message)
	out, err := ask("<message>\n"+masked+"\n</message>\n", callTimeout)
	if err != nil {
		return "", err
	}
	if err := complete(masked, out); err != nil {
		return "", err
	}
	return restoreBlocks(out, blocks)
}

// ask runs the CLI that is already signed in, with no tools, settings or saved session.
func ask(input string, limit time.Duration) (string, error) {
	claude := os.Getenv("CLAUDE_CODE_EXECPATH")
	if claude == "" {
		found, err := exec.LookPath("claude")
		if err != nil {
			return "", err
		}
		claude = found
	}
	ctx, cancel := context.WithTimeout(context.Background(), limit)
	defer cancel()
	cmd := exec.CommandContext(ctx, claude, "-p",
		"--model", setting(modelEnv, defaultModel),
		"--system-prompt", systemPrompt,
		"--output-format", "json",
		"--tools", "",
		"--setting-sources", "",
		"--strict-mcp-config",
		"--no-session-persistence")
	cmd.Env = append(os.Environ(), switchEnv+"=0", "MAX_THINKING_TOKENS=0")
	cmd.Dir = os.TempDir()
	cmd.Stdin = strings.NewReader(input)
	cmd.WaitDelay = time.Second
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	err := cmd.Run()
	if ctx.Err() != nil {
		return "", fmt.Errorf("the translator took longer than %s", limit)
	}
	// The CLI also reports its own failures as JSON, so stdout is read before the exit code.
	var answer struct {
		IsError bool   `json:"is_error"`
		Result  string `json:"result"`
	}
	if json.Unmarshal(stdout.Bytes(), &answer) != nil {
		if err == nil {
			err = errors.New("the output is not JSON")
		}
		return "", fmt.Errorf("the translator failed: %w %s", err, oneLine(stderr.String()))
	}
	if err != nil || answer.IsError {
		return "", fmt.Errorf("the translator failed: %s", oneLine(answer.Result))
	}
	return strings.TrimSpace(answer.Result), nil
}

// oneLine fits a program's error into the note under a message.
func oneLine(text string) string {
	runes := []rune(strings.Join(strings.Fields(text), " "))
	if len(runes) > 200 {
		return string(runes[:200]) + "..."
	}
	return string(runes)
}

var link = regexp.MustCompile("https?://[^\\s<>()\\[\\]\"'`]+")

// complete refuses an answer that lost a link, or that is too short to be the
// whole message. A model that replies to the message instead fails here too.
func complete(message, out string) error {
	before, after := words(message), words(out)
	if after*3 < before {
		return fmt.Errorf("the translation kept %d of %d words", after, before)
	}
	for _, url := range link.FindAllString(message, -1) {
		if url = strings.TrimRight(url, ".,;:!?*_"); !strings.Contains(out, url) {
			return fmt.Errorf("the translation lost the link %s", url)
		}
	}
	return nil
}

func words(text string) int { return len(strings.Fields(text)) }

func blockToken(i int) string { return fmt.Sprintf("⟦block %d⟧", i+1) }

// maskBlocks takes the fenced code out of a message and leaves a token line for
// each block. The model then cannot change code, and spends no time on a copy.
func maskBlocks(message string) (string, []string) {
	var out, block, blocks []string
	closer := ""
	flush := func() {
		blocks = append(blocks, strings.Join(block, "\n"))
		out = append(out, blockToken(len(blocks)-1))
		block, closer = nil, ""
	}
	for _, line := range strings.Split(message, "\n") {
		trimmed := strings.TrimSpace(line)
		if closer == "" {
			if closer = fence(trimmed); closer == "" {
				out = append(out, line)
				continue
			}
			block = []string{line}
			continue
		}
		block = append(block, line)
		if strings.HasPrefix(trimmed, closer) && strings.Trim(trimmed, closer[:1]) == "" {
			flush()
		}
	}
	if closer != "" {
		flush()
	}
	return strings.Join(out, "\n"), blocks
}

// fence answers the run of marks that opens a fenced block, or nothing.
func fence(line string) string {
	for _, mark := range []string{"`", "~"} {
		run := line[:len(line)-len(strings.TrimLeft(line, mark))]
		if len(run) >= 3 && !strings.Contains(line[len(run):], "`") {
			return run
		}
	}
	return ""
}

func restoreBlocks(text string, blocks []string) (string, error) {
	// The model can write a token in place of code that maskBlocks did not take out.
	if strings.Count(text, "⟦block ") > len(blocks) {
		return "", errors.New("the translation left out code")
	}
	lines := strings.Split(text, "\n")
	for i, block := range blocks {
		token := blockToken(i)
		at := -1
		for n, line := range lines {
			if strings.TrimSpace(line) == token {
				at = n
				break
			}
		}
		if at < 0 || strings.Count(text, token) != 1 {
			return "", fmt.Errorf("the translation lost code block %d", i+1)
		}
		lines[at] = block
	}
	return strings.Join(lines, "\n"), nil
}
