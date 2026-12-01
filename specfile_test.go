package slopfix

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestASpecificationIsNeverJudged(t *testing.T) {
	text := "The fixed part is 56 bytes. A reader checks the last 16 bytes for the magic.\n"
	for _, path := range []string{"SPEC.md", "docs/specification.md", "Spec.txt", "SPECIFICATION"} {
		assert.Empty(t, CheckContent(path, text), path)
		assert.Equal(t, text, fixAll(Request{Path: path, Content: text}).Text, path)
	}
	assert.NotEmpty(t, CheckContent("README.md", text), "a document with another name is still judged")
	assert.False(t, isSpecification("SPECS.md"))
	assert.False(t, isSpecification("spec/README.md"))
}
