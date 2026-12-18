package agent

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
)

// ApprovalInputDigest hashes a canonical JSON value without losing number precision.
// Malformed or trailing input cannot be approved.
func ApprovalInputDigest(raw json.RawMessage) (string, error) {
	d := json.NewDecoder(bytes.NewReader(raw))
	d.UseNumber()
	var value any
	if err := d.Decode(&value); err != nil {
		return "", err
	}
	if err := d.Decode(new(any)); err != io.EOF {
		return "", fmt.Errorf("trailing JSON")
	}
	b, err := json.Marshal(value)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(b)
	return fmt.Sprintf("%x", sum), nil
}
