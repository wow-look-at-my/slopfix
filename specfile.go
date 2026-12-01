// specfile.go holds isSpecification.

package slopfix

import (
	"path/filepath"
	"strings"
)

// isSpecification reports a file named SPEC or SPECIFICATION, in any case and
// with any extension. A format spec states exact numbers, so no rule reads it.
func isSpecification(path string) bool {
	base := filepath.Base(path)
	switch strings.ToUpper(strings.TrimSuffix(base, filepath.Ext(base))) {
	case "SPEC", "SPECIFICATION":
		return true
	}
	return false
}
