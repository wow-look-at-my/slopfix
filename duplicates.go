// IDNearDuplicate is a file that is nearly the same as another file of the same name.

package slopfix

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/wow-look-at-my/go-containers/set"
	"github.com/wow-look-at-my/slopfix/code"
	"github.com/wow-look-at-my/slopfix/commentfix"
	"github.com/wow-look-at-my/slopfix/markdown"
	"github.com/wow-look-at-my/slopfix/trace"
)

// IDNearDuplicate is a file that is nearly the same as another file of the same name.
const IDNearDuplicate = "repo/near-duplicate"

// NearDuplicateShare is the share of lines at which files of one name are the same file.
const NearDuplicateShare = 0.95

// perDirectoryNames are files a tool wants in each directory it reads, so some
// of them alike is normal.
var perDirectoryNames = set.Of(
	"package.json", "package-lock.json", "pnpm-lock.yaml", "pnpm-workspace.yaml", "yarn.lock", "tsconfig.json", "ts0.json", "justfile",
	"go.mod", "go.sum", "Cargo.toml", "Cargo.lock", "pyproject.toml",
	"Dockerfile", ".gitignore", ".gitattributes", ".dockerignore", ".editorconfig",
	"LICENSE", ClaudeFile, AgentsFile,
)

// DuplicateBlock is a range of lines in the later file, counting from one.
type DuplicateBlock struct{ Start, End int }

// DuplicateReport is one near-duplicate pair, with the portions of the later
// file that also appear in the earlier one.
type DuplicateReport struct {
	PathA, PathB string
	Share        float64
	Portions     []DuplicateBlock
}

// nearDuplicateReports answers every pair of files with one name that share
// lines above the threshold, and the portions of the later file to cut. It reads
// documents, and source a grammar parses. Any other file is data to a program.
func nearDuplicateReports(root string) ([]DuplicateReport, error) {
	defer trace.Phase("repo/near-duplicates")()
	byName := map[string][]string{}
	for _, path := range commentfix.TreeFilesMatching(root, func(path string) bool {
		return (IsDocument(path) || code.Parsed(path)) && !perDirectoryNames.Contains(filepath.Base(path))
	}) {
		// A symlink is the other file, not a copy of it.
		if info, err := os.Lstat(path); err != nil || !info.Mode().IsRegular() {
			continue
		}
		name := filepath.Base(path)
		byName[name] = append(byName[name], path)
	}
	var pairs []duplicatePair
	for _, paths := range byName {
		if len(paths) < 2 {
			continue
		}
		sort.Strings(paths)
		type read struct {
			path  string
			lines []string
		}
		var files []read
		for _, path := range paths {
			content, err := os.ReadFile(path)
			if err != nil {
				return nil, err
			}
			if bytes.IndexByte(content, 0) >= 0 {
				continue
			}
			files = append(files, read{path: path, lines: strings.Split(string(content), "\n")})
		}
		// Each copy is reported once, against the first path it matches.
		for i, b := range files {
			for _, a := range files[:i] {
				// A file with no text holds nothing to share.
				if len(nonBlank(a.lines)) == 0 || len(nonBlank(b.lines)) == 0 {
					continue
				}
				share := lineShare(nonBlank(a.lines), nonBlank(b.lines))
				if share < NearDuplicateShare {
					continue
				}
				pairs = append(pairs, duplicatePair{a: a.path, b: b.path, share: share, from: a.lines, lines: b.lines})
				break
			}
		}
	}
	return reportPairs(root, pairs)
}

// duplicatePair is a file and the earlier copy it matches.
type duplicatePair struct {
	a, b        string
	share       float64
	from, lines []string
	// shared are the definitions of a source file that both copies hold.
	shared []definition
}

// reportPairs answers a report for each pair with a portion to cut. A pair with
// none holds data, or code its own readers need, so it is no finding.
func reportPairs(root string, pairs []duplicatePair) ([]DuplicateReport, error) {
	names := set.New[string]()
	for i := range pairs {
		if IsDocument(pairs[i].b) {
			continue
		}
		pairs[i].shared = sharedDefinitions(pairs[i])
		for _, d := range pairs[i].shared {
			names.Add(d.name)
		}
	}
	used, err := usedNames(root, names)
	if err != nil {
		return nil, err
	}
	var out []DuplicateReport
	for _, p := range pairs {
		portions := unusedDefinitions(p, used)
		if IsDocument(p.b) {
			portions = duplicatedProse(p)
		}
		if len(portions) > 0 {
			out = append(out, DuplicateReport{PathA: p.a, PathB: p.b, Share: p.share, Portions: portions})
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].PathB < out[j].PathB })
	return out, nil
}

// lineCounts counts each trimmed line that holds text.
func lineCounts(lines []string) map[string]int {
	have := map[string]int{}
	for _, line := range nonBlank(lines) {
		have[line]++
	}
	return have
}

// duplicatedProse answers each prose block of a document whose every line also
// appears in the earlier copy. A fence, a table and a heading stay.
func duplicatedProse(p duplicatePair) []DuplicateBlock {
	have := lineCounts(p.from)
	var out []DuplicateBlock
	for _, block := range markdown.Split(strings.Join(p.lines, "\n")) {
		if block.Kind != markdown.Prose || !readsAsProse(p.b, block.Text()) {
			continue
		}
		portion := DuplicateBlock{Start: block.Start, End: block.Start + len(block.Lines) - 1}
		if blockShared(have, p.lines, portion) {
			out = append(out, portion)
		}
	}
	return out
}

// readsAsProse reports whether a paragraph of the document is prose. A .txt file
// can hold the input of a program, so only a sentence that closes counts there.
func readsAsProse(path, text string) bool {
	if !strings.EqualFold(filepath.Ext(path), ".txt") {
		return true
	}
	return strings.Contains(text, " ") && strings.ContainsAny(text[len(text)-1:], ".!?:")
}

// blockShared reports whether every line of a block also appears in the other
// file, so the block is one of that file's.
func blockShared(have map[string]int, b []string, block DuplicateBlock) bool {
	seen := map[string]int{}
	for i := block.Start - 1; i < block.End && i < len(b); i++ {
		trimmed := strings.TrimSpace(b[i])
		if trimmed == "" {
			continue
		}
		seen[trimmed]++
		if seen[trimmed] > have[trimmed] {
			return false
		}
	}
	return true
}

// commentStart moves a block's opening line back over the comment run directly
// above it, so the block carries its own documentation.
func commentStart(lines []string, at int) int {
	start := at
	for start > 0 {
		above := strings.TrimSpace(lines[start-1])
		if strings.HasPrefix(above, "//") || strings.HasPrefix(above, "#") ||
			strings.HasPrefix(above, "/*") || strings.HasPrefix(above, "*") {
			start--
			continue
		}
		break
	}
	return start
}

// removePortions deletes the line ranges from a file, from the last backward so
// an earlier range stays valid. The gate admits the removal only when every
// line it takes stands in other, the file the portions copy. And a markdown
// file keeps each code span and link in one of the files.
func removePortions(path, other string, portions []DuplicateBlock) error {
	content, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	twin, err := os.ReadFile(other)
	if err != nil {
		return err
	}
	lines := strings.Split(string(content), "\n")
	for i := len(portions) - 1; i >= 0; i-- {
		p := portions[i]
		if p.Start < 1 || p.End > len(lines) || p.Start > p.End {
			continue
		}
		for _, line := range lines[p.Start-1 : p.End] {
			if t := strings.TrimSpace(line); t != "" && !strings.Contains(string(twin), t) {
				return fmt.Errorf("remove a copy from %s: %q stands in no line of %s", path, t, other)
			}
		}
		lines = append(lines[:p.Start-1], lines[p.End:]...)
	}
	out := strings.Join(lines, "\n")
	if strings.HasSuffix(path, ".md") {
		if err := markdown.KeepsNodes([]string{string(content)}, []string{out, string(twin)}); err != nil {
			return fmt.Errorf("remove a copy from %s: %w", path, err)
		}
	}
	return os.WriteFile(path, []byte(out), 0o644)
}

// nearDuplicates reports each near-duplicate as a finding, with the portions a
// repair cuts.
func nearDuplicates(root string) ([]TreeFinding, []DuplicateReport, error) {
	reports, err := nearDuplicateReports(root)
	if err != nil {
		return nil, nil, err
	}
	var out []TreeFinding
	for _, r := range reports {
		relA, _ := filepath.Rel(root, r.PathA)
		relB, _ := filepath.Rel(root, r.PathB)
		out = append(out, repoFinding(relB, IDNearDuplicate,
			fmt.Sprintf("%.1f%% of its lines match %s", r.Share*100, filepath.ToSlash(relA)),
			"Delete the duplicated functions, classes or prose from this copy. `slopfix fix` does this."))
	}
	return out, reports, nil
}

// nonBlank answers the trimmed lines of s that hold text.
func nonBlank(s []string) []string {
	var out []string
	for _, line := range s {
		if line = strings.TrimSpace(line); line != "" {
			out = append(out, line)
		}
	}
	return out
}

// lineShare counts the lines files share, twice, over the lines of both. The
// share is symmetric, and a file much longer than the other scores low.
func lineShare(a, b []string) float64 {
	counts := map[string]int{}
	for _, line := range a {
		counts[line]++
	}
	shared := 0
	for _, line := range b {
		if counts[line] > 0 {
			shared++
			counts[line]--
		}
	}
	return float64(2*shared) / float64(len(a)+len(b))
}
