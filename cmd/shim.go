// shim runs a command the way the clean-bash and no-work-loss hooks would have
// rewritten it. The plugin's PATH shims call it, so a rewrite that auto mode
// refuses at PreToolUse still happens when the command runs.

package cmd

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"

	"github.com/spf13/cobra"
	"mvdan.cc/sh/v3/syntax"

	"github.com/wow-look-at-my/slopfix/bashclean"
	"github.com/wow-look-at-my/slopfix/noworkloss"
)

// shimDirEnv names the directory of the shims, which shim takes off PATH.
const shimDirEnv = "SLOPFIX_SHIM_DIR"

func init() {
	rootCmd.AddCommand(&cobra.Command{
		Use:                "shim TOOL [ARG...]",
		Short:              "Run TOOL with its arguments as the clean-bash and no-work-loss rewrites would",
		Args:               cobra.MinimumNArgs(1),
		DisableFlagParsing: true,
		RunE: func(_ *cobra.Command, args []string) error {
			return runShim(args[0], args[1:])
		},
	})
}

func runShim(tool string, args []string) error {
	path := withoutDir(os.Getenv("PATH"), os.Getenv(shimDirEnv))
	if err := os.Setenv("PATH", path); err != nil {
		return err
	}
	cwd, err := os.Getwd()
	if err != nil {
		return err
	}
	command, err := quoteCommand(tool, args)
	if err != nil {
		return err
	}
	cleaned := shimRewrite(command, cwd)
	if cleaned == command {
		bin, err := exec.LookPath(tool)
		if err != nil {
			return err
		}
		return syscall.Exec(bin, append([]string{tool}, args...), os.Environ())
	}
	bash, err := exec.LookPath("bash")
	if err != nil {
		return fmt.Errorf("slopfix shim: %s needs bash to run %q: %w", tool, cleaned, err)
	}
	return syscall.Exec(bash, []string{"bash", "-c", cleaned}, os.Environ())
}

// shimRewrite answers command as the hooks rewrite it. A command that a hook
// refuses comes back as it is. The refusal already reached the model at
// PreToolUse, and a script that calls the tool keeps the tool.
func shimRewrite(command, cwd string) string {
	res := bashclean.TransformIn(command, cwd)
	if res.Denied || !res.Changed {
		return noworkloss.GitlinkDrop(command, cwd)
	}
	return noworkloss.GitlinkDrop(strings.TrimPrefix(res.Command, "set -o pipefail\n"), cwd)
}

func quoteCommand(tool string, args []string) (string, error) {
	words := make([]string, 0, len(args)+1)
	for _, w := range append([]string{tool}, args...) {
		q, err := syntax.Quote(w, syntax.LangBash)
		if err != nil {
			return "", fmt.Errorf("slopfix shim: cannot quote %q: %w", w, err)
		}
		words = append(words, q)
	}
	return strings.Join(words, " "), nil
}

// withoutDir answers path with dir taken out of it.
func withoutDir(path, dir string) string {
	if dir == "" {
		return path
	}
	clean := filepath.Clean(dir)
	parts := strings.Split(path, string(os.PathListSeparator))
	parts = slices.DeleteFunc(parts, func(p string) bool { return p == "" || filepath.Clean(p) == clean })
	return strings.Join(parts, string(os.PathListSeparator))
}
