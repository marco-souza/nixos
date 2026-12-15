package harness

import (
	"crypto/rand"
	"fmt"
)

// NewSessionID is a random UUID v4, lowercase. Both claude and pi accept it
// as a fixed session ID, so a later command can resume the session.
func NewSessionID() string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		panic(err) // crypto/rand does not fail on supported platforms
	}
	b[6] = b[6]&0x0f | 0x40
	b[8] = b[8]&0x3f | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:])
}
