package sessions

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

func git(ctx context.Context, dir string, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, "git", append([]string{"-c", "core.fsmonitor=false", "-c", "core.hooksPath=" + os.DevNull, "-c", "user.name=Harness Router", "-c", "user.email=harness-router@localhost"}, args...)...)
	cmd.Dir = dir
	cmd.Env = append(nativeEnv(Target{}), "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL="+os.DevNull, "GIT_TERMINAL_PROMPT=0", "GIT_OPTIONAL_LOCKS=0")
	out, err := cmd.Output()
	if err == nil {
		return out, nil
	}
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		return nil, fmt.Errorf("Git exited with status %d", exit.ExitCode())
	}
	return nil, errors.New("could not start Git")
}

func inside(root, path string) bool {
	rel, err := filepath.Rel(root, path)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(os.PathSeparator)) && !filepath.IsAbs(rel)
}

// Build a private Git base from the exact source directory. This never updates the
// caller's index, refs, gitlinks or worktree registrations. Ignored/untracked
// secrets remain excluded by Git's own project ignore rules.
func makeSnapshot(ctx context.Context, home, source string) (result string, err error) {
	if _, err = os.Lstat(filepath.Join(source, ".git")); err != nil {
		return "", errors.New("isolated edits require a Git root at the exact working directory")
	}
	base := filepath.Join(home, "worktrees")
	if err = os.MkdirAll(base, 0700); err != nil {
		return "", err
	}
	tmp, err := os.MkdirTemp(base, "snapshot-")
	if err != nil {
		return "", err
	}
	defer func() {
		if err != nil {
			os.RemoveAll(tmp)
		}
	}()
	out, err := git(ctx, source, "ls-files", "--cached", "--others", "--exclude-standard", "-z", "--", ".")
	if err != nil {
		return "", err
	}
	entries := bytes.Split(out, []byte{0})
	if len(entries) > 100001 || len(out) > 16<<20 {
		return "", errors.New("workspace exceeds the snapshot path limit")
	}
	if _, err = git(ctx, tmp, "init", "--quiet"); err != nil {
		return "", err
	}
	var total int64
	for _, raw := range entries {
		if err = ctx.Err(); err != nil {
			return "", err
		}
		if len(raw) == 0 {
			continue
		}
		rel := filepath.FromSlash(string(raw))
		if !filepath.IsLocal(rel) || filepath.Clean(rel) != rel {
			return "", errors.New("invalid path in workspace index")
		}
		for _, part := range strings.Split(filepath.ToSlash(rel), "/") {
			if strings.EqualFold(part, ".git") {
				return "", errors.New("invalid git metadata path in snapshot")
			}
		}
		src, dst := filepath.Join(source, rel), filepath.Join(tmp, rel)
		fi, e := os.Lstat(src)
		if os.IsNotExist(e) {
			continue
		}
		if e != nil {
			return "", e
		}
		resolved, e := filepath.EvalSymlinks(filepath.Dir(src))
		if e != nil || !inside(source, resolved) {
			return "", errors.New("workspace contains an external directory link")
		}
		if fi.IsDir() {
			return "", errors.New("isolated snapshot cannot include an unmaterialized submodule")
		}
		if e = os.MkdirAll(filepath.Dir(dst), 0700); e != nil {
			return "", e
		}
		if fi.Mode()&os.ModeSymlink != 0 {
			target, e := os.Readlink(src)
			if e != nil || filepath.IsAbs(target) || !inside(source, filepath.Join(filepath.Dir(src), target)) {
				return "", errors.New("workspace contains an external symbolic link")
			}
			// Resolve chained links too. A dangling link is allowed only when its textual path stays inside.
			if end, e := filepath.EvalSymlinks(src); e == nil && !inside(source, end) {
				return "", errors.New("workspace contains an external symbolic link")
			}
			if e = os.Symlink(target, dst); e != nil {
				return "", e
			}
			continue
		}
		if !fi.Mode().IsRegular() {
			return "", errors.New("unsupported special file in workspace")
		}
		total += fi.Size()
		if total > 1<<30 {
			return "", errors.New("workspace exceeds the isolated snapshot size limit")
		}
		if e = copySnapshotFile(src, dst, fi); e != nil {
			return "", e
		}
	}
	if _, err = git(ctx, tmp, "add", "-f", "--all", "--", "."); err != nil {
		return "", err
	}
	if _, err = git(ctx, tmp, "-c", "commit.gpgSign=false", "commit", "--allow-empty", "--quiet", "-m", "Original working directory"); err != nil {
		return "", err
	}
	return tmp, nil
}

func copySnapshotFile(src, dst string, fi os.FileInfo) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	opened, err := in.Stat()
	if err != nil || !os.SameFile(fi, opened) {
		return errors.New("workspace changed during snapshot")
	}
	out, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_EXCL, fi.Mode().Perm()&0700)
	if err != nil {
		return err
	}
	n, err := io.CopyN(out, in, fi.Size())
	closeErr := out.Close()
	if err != nil || n != fi.Size() {
		return errors.New("file changed during workspace snapshot")
	}
	after, err := in.Stat()
	if err != nil || after.Size() != fi.Size() || !after.ModTime().Equal(fi.ModTime()) {
		return errors.New("file changed during workspace snapshot")
	}
	return closeErr
}

// Git inspects sibling administrative directories during worktree add/remove.
// Concurrent registrations can observe .git/worktrees/<id> before commondir
// exists. Serialize only metadata changes on the same private snapshot.
var worktreeRegistrations sync.Map // snapshot directory -> chan struct{}

func withWorktreeRegistry(ctx context.Context, base string, update func() error) error {
	done := make(chan struct{})
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		current, busy := worktreeRegistrations.LoadOrStore(base, done)
		if !busy {
			defer func() {
				worktreeRegistrations.Delete(base)
				close(done)
			}()
			return update()
		}
		select {
		case <-current.(chan struct{}):
		case <-ctx.Done():
			return ctx.Err()
		}
	}
}

func addWorktree(ctx context.Context, home, base, id string) (string, error) {
	if base == "" || !filepath.IsLocal(id) || filepath.Base(id) != id || id == "." {
		return "", errors.New("invalid isolated Git worktree")
	}
	path := filepath.Join(home, "worktrees", id)
	// Reserve only this session's directory; cleanup must never touch a
	// pre-existing worktree or the calling workspace.
	if err := os.Mkdir(path, 0700); err != nil {
		return "", fmt.Errorf("reserving isolated worktree: %w", err)
	}
	if err := withWorktreeRegistry(ctx, base, func() error {
		// Finish a short registration before honoring cancellation. Killing Git
		// mid-registration can strand a half-written shared directory.
		register, stop := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
		defer stop()
		_, err := git(register, base, "worktree", "add", "--quiet", "--detach", "--no-checkout", "--", path, "HEAD")
		return err
	}); err != nil {
		return "", fmt.Errorf("registering isolated worktree: %w", errors.Join(err, os.RemoveAll(path)))
	}
	// Files and the index belong to the individual child. They can be
	// populated in parallel for all successfully registered siblings.
	if _, err := git(ctx, path, "read-tree", "--reset", "-u", "HEAD"); err != nil {
		// A failed or canceled checkout must leave this session ID reusable.
		cleanup, stop := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
		defer stop()
		removeErr := withWorktreeRegistry(cleanup, base, func() error {
			_, err := git(cleanup, base, "worktree", "remove", "--force", "--", path)
			return err
		})
		return "", fmt.Errorf("populating isolated worktree: %w", errors.Join(err, removeErr))
	}
	return path, nil
}

type diffBuffer struct {
	bytes.Buffer
	clipped bool
}

func (b *diffBuffer) Write(p []byte) (int, error) {
	n := len(p)
	left := maxFinal - b.Len()
	if n > left {
		b.clipped = true
		p = p[:left]
	}
	b.Buffer.Write(p)
	return n, nil
}

// Diff runs only in the isolated per-session worktree. The source checkout and
// its index are never changed. Include permitted new files in the result.
func (m *Manager) diff(ctx context.Context, ws, id string) (Response, error) {
	m.mu.Lock()
	s, _, t := m.lookup(ws, id)
	if t != nil {
		s = m.sessions[t.SessionID]
	}
	if s == nil {
		m.mu.Unlock()
		return Response{}, ErrNotFound
	}
	dir := s.Worktree
	m.mu.Unlock()
	if dir == "" {
		return Response{}, fmt.Errorf("%w: this session has no isolated worktree", ErrInvalid)
	}
	if !inside(filepath.Join(m.home, "worktrees"), dir) {
		return Response{}, ErrInvalid
	}
	var out diffBuffer
	run := func(args ...string) error {
		cmd := exec.CommandContext(ctx, "git", append([]string{"--no-pager", "-c", "core.fsmonitor=false", "-c", "core.hooksPath=" + os.DevNull}, args...)...)
		cmd.Dir = dir
		cmd.Env = append(nativeEnv(Target{}), "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL="+os.DevNull, "GIT_OPTIONAL_LOCKS=0")
		cmd.Stdout = &out
		err := cmd.Run()
		var exit *exec.ExitError
		if errors.As(err, &exit) && exit.ExitCode() == 1 && len(args) > 1 && args[1] == "--no-index" {
			return nil
		}
		return err
	}
	if err := run("diff", "--no-ext-diff", "--no-textconv", "HEAD", "--", "."); err != nil {
		return Response{}, errors.New("cannot compute isolated worktree diff")
	}
	files, err := git(ctx, dir, "ls-files", "--others", "--exclude-standard", "-z", "--", ".")
	if err != nil {
		return Response{}, err
	}
	for _, item := range bytes.Split(files, []byte{0}) {
		if len(item) == 0 || out.clipped {
			continue
		}
		rel := string(item)
		if !filepath.IsLocal(rel) || !boundedPath(dir, filepath.Join(dir, filepath.Dir(rel))) {
			return Response{}, ErrInvalid
		}
		if err = run("diff", "--no-index", "--no-ext-diff", "--no-textconv", "--", os.DevNull, rel); err != nil {
			return Response{}, errors.New("cannot compute untracked file diff")
		}
	}
	return Response{Diff: out.String(), Truncated: out.clipped}, nil
}
