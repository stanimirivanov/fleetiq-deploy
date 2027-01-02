package main

import (
	"io"
	"testing"
)

type digestWriter func([]byte) (int, error)

func (w digestWriter) Write(p []byte) (int, error) { return w(p) }

func TestDigestDelivery(t *testing.T) {
	const id = "sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	const line = id + "\n"
	for _, tc := range []struct {
		name string
		n    int
		err  error
		ok   bool
	}{
		{"complete", len(line), nil, true},
		{"missing newline", len(line) - 1, nil, false},
		{"partial error", 7, io.ErrClosedPipe, false},
		{"full count with error", len(line), io.ErrClosedPipe, false},
		{"no progress", 0, nil, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			calls := 0
			out := digestWriter(func(p []byte) (int, error) {
				calls++
				if calls != 1 || string(p) != line {
					t.Fatalf("write %d: %q", calls, p)
				}
				return tc.n, tc.err
			})
			if ok := writeDigest(out, id); ok != tc.ok || calls != 1 {
				t.Fatalf("delivered=%t, writes=%d", ok, calls)
			}
		})
	}
}
