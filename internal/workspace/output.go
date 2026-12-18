package workspace

import "bytes"

// setupOutput bounds output retained from an untrusted script.
type setupOutput struct{ bytes.Buffer }

func (b *setupOutput) Write(p []byte) (int, error) {
	n := len(p)
	remaining := (1 << 20) - b.Len()
	if remaining > 0 {
		if len(p) > remaining {
			p = p[:remaining]
		}
		_, _ = b.Buffer.Write(p)
	}
	return n, nil
}
