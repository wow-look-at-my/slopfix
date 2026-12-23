// Package gitread reads a git repository in-process.
//
// The rules ask many small questions of one repository. Is this path ignored,
// what attributes does it carry, what did this blob hold at the base. Each
// question as a git subprocess costs a fork and an exec. This package answers
// them from the files git writes, and keeps what it reads for the next caller.
package gitread

import (
	"crypto/sha1"
	"crypto/sha256"
	"fmt"
	"hash"
	"strconv"
)

// OID is a SHA-1 or a SHA-256 object name.
type OID struct {
	sum  [sha256.Size]byte
	size uint8
}

// bytes answers the raw name.
func (o *OID) bytes() []byte { return o.sum[:o.size] }

// String answers the hexadecimal form.
func (o OID) String() string {
	const hex = "0123456789abcdef"
	var out [sha256.Size * 2]byte
	for i, b := range o.bytes() {
		out[i*2] = hex[b>>4]
		out[i*2+1] = hex[b&0x0f]
	}
	return string(out[:int(o.size)*2])
}

// IsZero reports whether every byte of the object name is zero.
func (o OID) IsZero() bool { return o.sum == [sha256.Size]byte{} }

// ParseOID reads a full hexadecimal object name.
func ParseOID(s string) (OID, error) {
	if len(s) != sha1.Size*2 && len(s) != sha256.Size*2 {
		return OID{}, fmt.Errorf("gitread: %q is not a full object name", s)
	}
	out := OID{size: uint8(len(s) / 2)}
	for i := range out.bytes() {
		hi, ok1 := hexVal(s[i*2])
		lo, ok2 := hexVal(s[i*2+1])
		if !ok1 || !ok2 {
			return OID{}, fmt.Errorf("gitread: %q is not a full object name", s)
		}
		out.sum[i] = hi<<4 | lo
	}
	return out, nil
}

func hexVal(c byte) (byte, bool) {
	switch {
	case c >= '0' && c <= '9':
		return c - '0', true
	case c >= 'a' && c <= 'f':
		return c - 'a' + 10, true
	case c >= 'A' && c <= 'F':
		return c - 'A' + 10, true
	}
	return 0, false
}

func oidOf(b []byte) OID {
	var out OID
	out.size = uint8(copy(out.sum[:], b))
	return out
}

// hashBlob answers the name git gives a blob with this content, where an
// object name holds oidSize bytes.
func hashBlob(data []byte, oidSize int) OID {
	var h hash.Hash
	if oidSize == sha256.Size {
		h = sha256.New()
	} else {
		h = sha1.New()
	}
	h.Write([]byte("blob "))
	h.Write([]byte(strconv.Itoa(len(data))))
	h.Write([]byte{0})
	h.Write(data)
	return oidOf(h.Sum(nil))
}
