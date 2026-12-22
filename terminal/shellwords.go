// shellwords.go resolves the files and directories a command names.

package terminal

import (
	"io"
	"os"
	"path/filepath"
	"strings"
)

// apeMagics open an Actually Portable Executable.
var apeMagics = []string{"MZqFpD='", "jartsr='", "APEDBG='"}

// isAPE reports whether path holds an APE binary.
func isAPE(path string) bool {
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer f.Close()
	buf := make([]byte, len(apeMagics[0]))
	if _, err := io.ReadFull(f, buf); err != nil {
		return false
	}
	for _, magic := range apeMagics {
		if string(buf) == magic {
			return true
		}
	}
	return false
}

func hasShellShebang(path string) bool {
	if path == "" {
		return false
	}
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer f.Close()
	buf := make([]byte, 128)
	n, _ := f.Read(buf)
	line := string(buf[:n])
	if i := strings.IndexByte(line, '\n'); i >= 0 {
		line = line[:i]
	}
	if !strings.HasPrefix(line, "#!") {
		return false
	}
	for _, field := range strings.Fields(line[2:]) {
		if IsShell(filepath.Base(field)) {
			return true
		}
	}
	return false
}

// Abs resolves an operand against the directory its command runs in. An empty
// result means the answer is not knowable, which every caller treats as deny.
func Abs(cwd, p string) string {
	if p == "" {
		return ""
	}
	if strings.HasPrefix(p, "~") {
		home, err := os.UserHomeDir()
		if err != nil {
			return ""
		}
		p = filepath.Join(home, strings.TrimPrefix(p, "~"))
	}
	if filepath.IsAbs(p) {
		return filepath.Clean(p)
	}
	if cwd == UnknownDir {
		return ""
	}
	return filepath.Clean(filepath.Join(cwd, p))
}

// resolveDir computes the directory a cd lands in. An operand that is not
// statically known -- `cd $DIR`, `cd -` -- yields the unknown marker, which makes
// every later write in the chain undecidable and therefore denied.
func resolveDir(cwd string, eff []Word) string {
	for _, a := range eff[1:] {
		if a.Text == "-" {
			return UnknownDir
		}
		if strings.HasPrefix(a.Text, "-") {
			continue
		}
		if !a.Static {
			return UnknownDir
		}
		return Abs(cwd, a.Text)
	}
	if home, err := os.UserHomeDir(); err == nil {
		return filepath.Clean(home) // bare `cd`
	}
	return UnknownDir
}
