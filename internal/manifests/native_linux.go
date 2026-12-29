package manifests

import (
	"context"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/stanimirivanov/deployment-primitives/inputset"
	"github.com/stanimirivanov/deployment-primitives/process"
)

// Pin each directory without following links, including ancestors of the cache.
// The SDK checks owner and permissions on the pinned root and every member.
func cacheRoot(path string) (*os.Root, error) {
	if !filepath.IsAbs(path) || filepath.Clean(path) != path || path == "/" {
		return nil, os.ErrInvalid
	}
	dir, err := os.Open("/")
	if err != nil {
		return nil, err
	}
	for _, part := range strings.Split(path[1:], "/") {
		fd, err := syscall.Openat(int(dir.Fd()), part, syscall.O_NOFOLLOW|syscall.O_DIRECTORY|syscall.O_CLOEXEC|syscall.O_RDONLY, 0)
		dir.Close()
		if err != nil {
			return nil, err
		}
		dir = os.NewFile(uintptr(fd), part)
	}
	defer dir.Close()
	return os.OpenRoot("/proc/self/fd/" + strconv.Itoa(int(dir.Fd())))
}

func AcquireNative(ctx context.Context, path string, inputs []Input, limit int64) (InputSet, error) {
	root, err := cacheRoot(path)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	entries := make([]inputset.Entry, len(inputs))
	for i, in := range inputs {
		digest, err := hex.DecodeString(in.SHA256)
		if err != nil || len(digest) != 32 {
			return nil, os.ErrInvalid
		}
		entries[i] = inputset.Entry{Name: in.Name, SHA256: [32]byte(digest), MaxBytes: in.MaxBytes}
	}
	set, err := inputset.Verify(ctx, root, entries, inputset.Limits{Members: len(entries), Bytes: limit})
	if err != nil {
		return nil, err
	}
	return set, nil
}

func ExecuteNative(ctx context.Context, call Invocation) ([]byte, error) {
	f, err := os.Open(call.Program)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	spec := process.Spec{Executable: f, Timeout: call.Timeout, Cleanup: 2 * time.Second, MaxStdout: call.MaxOutputBytes, MaxStderr: call.MaxOutputBytes}
	result, err := process.Run(ctx, spec.WithInvocation(append([]string{call.Program}, call.Args...), call.Dir, call.Env, nil))
	// Conftest with --fail-on-warn reserves exit 1 for warnings and 2 for failures.
	refusalStatus := 1
	if filepath.Base(call.Program) == "conftest" {
		refusalStatus = 2
	}
	if result.Evidence.CleanupConfirmed && result.Evidence.Completed == process.Yes && refused(err, refusalStatus) {
		return nil, errRejected
	}
	if err != nil {
		return nil, err
	}
	if !result.Evidence.CleanupConfirmed || result.Evidence.Executed != process.Yes {
		return nil, errors.New("native execution unconfirmed")
	}
	return result.Stdout(), nil
}

// A negative fixture must exit normally with its expected status. Concurrent
// timeout, cleanup, launch and pipe errors invalidate the observation.
var errRejected = errors.New("native fixture refused")

func refused(err error, status int) bool {
	if joined, ok := err.(interface{ Unwrap() []error }); ok {
		causes := joined.Unwrap()
		return len(causes) == 1 && refused(causes[0], status)
	}
	exit, ok := err.(*process.ExitError)
	return ok && exit.Status.Exited() && exit.Status.ExitStatus() == status
}
