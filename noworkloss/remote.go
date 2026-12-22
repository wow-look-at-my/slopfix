// A commit can be made without any file ever existing locally: the GitHub contents API takes the bytes in the request body.

package noworkloss

import (
	"strings"

	"github.com/wow-look-at-my/go-containers/set"
	"github.com/wow-look-at-my/slopfix/terminal"
)

// A commit can be made without any file ever existing locally: the GitHub
// contents API takes the bytes in the request body. The createCommitOnBranch
// mutation takes them in a GraphQL variable. Both are judged here.

func remoteWrites(seg terminal.Segment, name string, rest []terminal.Word) ([]write, bool) {
	switch name {
	case "gh":
		return ghAPIWrites(rest)
	case "curl", "wget", "http", "httpie":
		return httpAPIWrites(name, rest)
	}
	return nil, false
}

var ghAPIValueFlags = set.Of[string](
	"-X", "--method", "-H", "--header",
	"-f", "--raw-field", "-F", "--field",
	"-q", "--jq", "-t", "--template", "--input",
)

func ghAPIWrites(rest []terminal.Word) ([]write, bool) {
	flags, operands := scanArgs(rest, ghAPIValueFlags)
	if len(operands) == 0 || operands[0].Text != "api" {
		return nil, false
	}
	if strings.Contains(argvText(rest), "createCommitOnBranch") {
		return []write{{route: "gh api graphql createCommitOnBranch", opaque: serverSideReason}}, true
	}
	method := ""
	for _, f := range []string{"-X", "--method"} {
		if v, ok := flags[f]; ok {
			method = strings.ToUpper(v.Text)
		}
	}
	if len(operands) > 1 && isContentsEndpoint(operands[1].Text) && writingMethod(method) {
		return []write{{route: "gh api " + method + " " + operands[1].Text, opaque: serverSideReason}}, true
	}
	return nil, true
}

func httpAPIWrites(name string, rest []terminal.Word) ([]write, bool) {
	text := argvText(rest)
	if !strings.Contains(text, "api.github.com") && !strings.Contains(text, "/repos/") {
		return nil, false
	}
	if strings.Contains(text, "createCommitOnBranch") {
		return []write{{route: name + " graphql createCommitOnBranch", opaque: serverSideReason}}, true
	}
	flags, operands := scanArgs(rest, set.Of[string](
		"-X", "--request", "-H", "--header",
		"-d", "--data", "-u", "--user", "-o", "--output",
		"--method",
	))
	method := ""
	for _, f := range []string{"-X", "--request", "--method"} {
		if v, ok := flags[f]; ok {
			method = strings.ToUpper(v.Text)
		}
	}
	for _, o := range operands {
		if isContentsEndpoint(o.Text) && writingMethod(method) {
			return []write{{route: name + " " + method + " " + o.Text, opaque: serverSideReason}}, true
		}
	}
	return nil, false
}

const serverSideReason = "a commit made through the GitHub API, where the file content rides in the request and never exists as a file. Edit the file with Edit or Write and push it"

func isContentsEndpoint(s string) bool {
	return strings.Contains(s, "/contents/") || strings.HasSuffix(s, "/contents")
}

func writingMethod(m string) bool {
	switch m {
	case "PUT", "POST", "PATCH", "DELETE":
		return true
	}
	return false
}

func argvText(rest []terminal.Word) string {
	var b strings.Builder
	for _, a := range rest {
		b.WriteString(a.Text)
		b.WriteByte(' ')
	}
	return b.String()
}
