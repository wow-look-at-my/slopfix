// inventory_list_tables.go finds the fences, headings and tables of a document.

package counts

import (
	"regexp"
	"strings"
)

var (
	fenceOpen   = regexp.MustCompile("^ {0,3}(`{3,}|~{3,})")
	headingOpen = regexp.MustCompile(`^ {0,3}#{1,6}(\s|$)`)
	tableRule   = regexp.MustCompile(`^\|?\s*:?-+:?\s*(\|\s*:?-+:?\s*)*\|?$`)
)

// structure is where a document's fences, headings and tables sit, by line from zero.
type structure struct {
	fence   []bool
	heading []bool
	table   []bool
}

func scan(lines []string) structure {
	s := structure{fence: make([]bool, len(lines)), heading: make([]bool, len(lines)), table: make([]bool, len(lines))}
	for i := 0; i < len(lines); i++ {
		if m := fenceOpen.FindStringSubmatch(lines[i]); m != nil {
			j := i + 1
			for j < len(lines) && !closesFence(lines[j], m[1]) {
				j++
			}
			end := min(j, len(lines)-1)
			for k := i; k <= end; k++ {
				s.fence[k] = true
			}
			i = end
			continue
		}
		if headingOpen.MatchString(lines[i]) {
			s.heading[i] = true
			continue
		}
		if piped(lines[i]) && i+1 < len(lines) && tableRule.MatchString(strings.TrimSpace(lines[i+1])) {
			j := i + 2
			for j < len(lines) && piped(lines[j]) && !fenceOpen.MatchString(lines[j]) {
				j++
			}
			for k := i; k < j; k++ {
				s.table[k] = true
			}
			i = j - 1
		}
	}
	return s
}

func piped(line string) bool { return strings.HasPrefix(strings.TrimSpace(line), "|") }

func closesFence(line, fence string) bool {
	trimmed := strings.TrimSpace(line)
	return strings.HasPrefix(trimmed, fence) && strings.Trim(trimmed, fence[:1]) == ""
}

// headingText answers where the words of a heading line open.
func headingText(line string) int {
	at := len(line) - len(strings.TrimLeft(line, " "))
	for at < len(line) && line[at] == '#' {
		at++
	}
	for at < len(line) && (line[at] == ' ' || line[at] == '\t') {
		at++
	}
	return at
}

// inlineCuts answers the enumerations of text, at offset base. whole reports
// that no statement is left once they go: the enumerations are the content
// of text, and the cuts are its whole sentences.
func inlineCuts(text string, base int) (cuts []ProseCut, whole bool) {
	lead := len(text) - len(strings.TrimLeft(text, " \t"))
	text = strings.TrimSpace(text)
	cuts = ProseCuts(text)
	if len(cuts) == 0 {
		return nil, false
	}
	whole = !keepsWords(text, spansOf(cuts))
	for i := range cuts {
		cuts[i].Start += base + lead
		cuts[i].End += base + lead
	}
	return cuts, whole
}
