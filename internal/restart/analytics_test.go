package restart

import (
	"os"
	"testing"
)

func TestRouterReadClass(t *testing.T) {
	for _, c := range []struct {
		uid, gid uint32
		mode     os.FileMode
		readable bool
	}{
		{10001, 10001, 0004, false}, {10001, 10001, 0600, true},
		{1000, 10001, 0604, false}, {1000, 10001, 0640, true},
		{1000, 1000, 0640, false}, {1000, 1000, 0644, true},
	} {
		if routerReadable(c.uid, c.gid, c.mode) != c.readable {
			t.Errorf("router read permission %+v", c)
		}
	}
}
