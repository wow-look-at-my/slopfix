// data.go tells the lines a program reads from the lines a person reads.

package markdown

import (
	"regexp"
	"strings"
)

// checksumLine matches a line that sha256sum or a tool like it writes and reads back. That is a digest and a file name, or the BSD form with the name first.
var checksumLine = regexp.MustCompile(`^(?:\\?(?:[0-9A-Fa-f]{128}|[0-9A-Fa-f]{96}|[0-9A-Fa-f]{64}|[0-9A-Fa-f]{56}|[0-9A-Fa-f]{40}|[0-9A-Fa-f]{32})(?:(?: [ *]|\t+)\S.*| \S+)|[A-Z][A-Z0-9/-]* \(.+\) = [0-9A-Fa-f]{32,128})$`)

// nameField matches a field with a dot or a slash inside it, such as `a.cpp` or `src/a`.
var nameField = regexp.MustCompile(`^[\w./+-]*\w[./]\w[\w./+-]*$`)

// isNameRows reports a paragraph whose every line is a row of file names, such
// as `a.cpp b.cpp`. A program reads each row by its line.
func isNameRows(lines []string) bool {
	for _, line := range lines {
		fields := strings.Fields(line)
		if len(fields) < 2 {
			return false
		}
		for _, field := range fields {
			if !nameField.MatchString(field) {
				return false
			}
		}
	}
	return len(lines) > 0
}

// IsData reports a text that holds no prose: a lone token such as a version,
// only checksum lines, or only rows of file names.
func IsData(content string) bool {
	var lines []string
	checksums := true
	for _, line := range strings.Split(content, "\n") {
		if line = strings.TrimSpace(line); line != "" {
			lines = append(lines, line)
			checksums = checksums && checksumLine.MatchString(line)
		}
	}
	if len(lines) == 0 {
		return false
	}
	if checksums || isNameRows(lines) {
		return true
	}
	// A URL is a token too, and a closing mark makes the word a sentence.
	return len(lines) == 1 && !strings.ContainsAny(lines[0], " \t") && !strings.ContainsAny(lines[0][len(lines[0])-1:], ".!?:")
}
