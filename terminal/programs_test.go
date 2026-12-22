package terminal

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// written spells the files a command writes, relative to /w.
func written(t *testing.T, command string) string {
	t.Helper()
	segs, _, ok := ParseSegments(command, "/w")
	require.True(t, ok, command)
	require.Len(t, segs, 1, command)
	name := CommandName(segs[0].Argv[0].Text)
	p, _ := ProgramNamed(name)
	var out []string
	for _, w := range p.FileWrites(name, segs[0].Argv[1:], segs[0].Cwd) {
		if w.Whole {
			out = append(out, w.Route+": "+w.Dir+"/")
			continue
		}
		for _, f := range w.Paths {
			out = append(out, w.Route+": "+f.Text)
		}
	}
	return strings.Join(out, " | ")
}

func TestAWriteEntryNamesTheFile(t *testing.T) {
	for command, want := range map[string]string{
		"tee a b":                          "tee: a | tee: b",
		"dd if=x of=y":                     "dd of=: y",
		"truncate -s 0 a":                  "truncate: a",
		"truncate -r ref a":                "",
		"patch -p1":                        "patch: /w/",
		"patch -o out in":                  "patch -o: out",
		"tar -xzf a.tgz":                   "tar -x: /w/",
		"tar -xzf a.tgz -C out":            "tar -x: /w/out/",
		"tar -czf out.tgz src":             "tar -f: out.tgz",
		"tar -tzf a.tgz":                   "",
		"curl -sLo out u":                  "curl -o: out",
		"curl -s u":                        "",
		"curl -o /dev/null -D h u":         "curl -D: h",
		"curl -sLO --output-dir d u":       "curl -O: /w/d/",
		"wget u":                           "wget: /w/",
		"wget -O out u":                    "wget -O: out",
		"gh release download v1 -D d":      "gh release download: /w/d/",
		"gh -R o/r release download -O f":  "gh release download -O: f",
		"gh pr view 1":                     "",
		"sort -o a b":                      "sort -o: a",
		"split -l 5 in out/part":           "split: /w/out/",
		"split -l 5 in":                    "split: /w/",
		"gzip a":                           "gzip: a",
		"gzip -c a":                        "",
		"zip out.zip a b":                  "zip: out.zip",
		"docker cp c:/x .":                 "docker cp: .",
		"docker cp x container:/x":         "",
		"docker ps":                        "",
		"xxd -r dump out":                  "xxd -r: out",
		"xxd in out":                       "",
		"openssl enc -in a -out b":         "openssl -out: b",
		`curl -o "$X" u`:                   "curl -o: ",
	} {
		assert.Equal(t, want, written(t, command), command)
	}
}

func TestTheShippedProgramsAreValid(t *testing.T) {
	require.NoError(t, ValidatePrograms(programsXML))
}

func TestProgramsFailOnInvalidContent(t *testing.T) {
	for name, c := range map[string]struct{ body, want string }{
		"one name twice":            {`<program name="a"/><program name="b,a"/>`, "repeats the one"},
		"a write with no place":     {`<program name="a"><write/></program>`, "needs one of file, dir, operand, assignment"},
		"an unknown kind of loss":   {`<git valueFlags="-C"><verb name="x"><destroys loses="time" instead="y"/></verb></git>`, "does not know"},
		"a loss that says nothing":  {`<git valueFlags="-C"><verb name="x"><destroys instead="y"/></verb></git>`, "needs one of loses, reach"},
		"an unknown attribute":      {`<program name="a" color="red"/>`, `"color"`},
		"an operand nobody defined": {`<program name="a"><write operand="fifth"/></program>`, "operand"},
	} {
		err := ValidatePrograms([]byte(`<programs case="sensitive">` + c.body + `</programs>`))
		assert.ErrorContains(t, err, c.want, name)
	}
}

func TestAMissingWordSetStopsTheProgram(t *testing.T) {
	assert.Panics(t, func() { WordSet("no-such-set") })
}
