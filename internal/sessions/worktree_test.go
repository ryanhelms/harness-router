package sessions

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestConcurrentWorktreeRegistrationAndCheckoutRecovery(t *testing.T) {
	ctx := context.Background()
	home, source := realDir(t), realDir(t)
	if _, err := git(ctx, source, "init", "--quiet"); err != nil {
		t.Fatal(err)
	}
	const content = "shared immutable fixture\n"
	if err := os.WriteFile(filepath.Join(source, "tracked"), []byte(content), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := git(ctx, source, "add", "--", "tracked"); err != nil {
		t.Fatal(err)
	}
	before, err := git(ctx, source, "status", "--porcelain=v1", "-z")
	if err != nil {
		t.Fatal(err)
	}
	base, err := makeSnapshot(ctx, home, source)
	if err != nil {
		t.Fatal(err)
	}
	// A missing fixture blob permits detached registration but forces file
	// population to fail. Recovery must remove the child and its registration.
	hash, err := git(ctx, base, "rev-parse", "HEAD:tracked")
	if err != nil {
		t.Fatal(err)
	}
	id := strings.TrimSpace(string(hash))
	blob := filepath.Join(base, ".git", "objects", id[:2], id[2:])
	if err = os.Rename(blob, blob+".saved"); err != nil {
		t.Fatal(err)
	}
	if _, err = addWorktree(ctx, home, base, "child-0"); err == nil || !strings.Contains(err.Error(), "populating isolated worktree") {
		t.Fatal("expected checkout failure", err)
	}
	if _, err = os.Lstat(filepath.Join(home, "worktrees", "child-0")); !os.IsNotExist(err) {
		t.Fatal("failed checkout retained its directory", err)
	}
	registered, err := git(ctx, base, "worktree", "list", "--porcelain")
	if err != nil || strings.Count(string(registered), "worktree ") != 1 {
		t.Fatal("failed checkout retained Git registration", err)
	}
	if err = os.Rename(blob+".saved", blob); err != nil {
		t.Fatal(err)
	}

	// Start a maximum-size fan-out on the same snapshot, including another
	// attempt at child-0. Every checkout must own its index and writable files.
	const count = 8
	var dirs [count]string
	var failures [count]error
	start := make(chan struct{})
	var wg sync.WaitGroup
	for i := range count {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			dirs[i], failures[i] = addWorktree(ctx, home, base, fmt.Sprintf("child-%d", i))
		}()
	}
	close(start)
	wg.Wait()
	indexes := map[string]bool{}
	for i, dir := range dirs {
		if err = failures[i]; err != nil {
			t.Fatal("parallel checkout", i, err)
		}
		data, err := os.ReadFile(filepath.Join(dir, "tracked"))
		if err != nil || string(data) != content {
			t.Fatal("sibling modified this checkout", i, err)
		}
		if err = os.WriteFile(filepath.Join(dir, "tracked"), []byte(fmt.Sprint(i)), 0600); err != nil {
			t.Fatal(err)
		}
		idx, err := git(ctx, dir, "rev-parse", "--git-path", "index")
		if err != nil {
			t.Fatal(err)
		}
		index := strings.TrimSpace(string(idx))
		if !filepath.IsAbs(index) {
			index = filepath.Join(dir, index)
		}
		if indexes[index] {
			t.Fatal("two worktrees share an index")
		}
		indexes[index] = true
	}
	if _, err := addWorktree(ctx, home, base, "child-0"); !errors.Is(err, os.ErrExist) {
		t.Fatal("existing checkout was reused", err)
	}
	untouched, err := os.ReadFile(filepath.Join(dirs[0], "tracked"))
	if err != nil || string(untouched) != "0" {
		t.Fatal("existing checkout was changed", err)
	}
	data, err := os.ReadFile(filepath.Join(source, "tracked"))
	if err != nil || string(data) != content {
		t.Fatal("source working copy changed", err)
	}
	after, err := git(ctx, source, "status", "--porcelain=v1", "-z")
	if err != nil || !bytes.Equal(before, after) {
		t.Fatal("source index changed", err)
	}
	if _, err = os.Lstat(filepath.Join(source, ".git", "worktrees")); !os.IsNotExist(err) {
		t.Fatal("registered a worktree on the source", err)
	}
}

func TestWaitingToRegisterAnIsolatedWorktreeIsCancelable(t *testing.T) {
	home, base, other := realDir(t), realDir(t), realDir(t)
	if err := os.Mkdir(filepath.Join(home, "worktrees"), 0700); err != nil {
		t.Fatal(err)
	}
	err := withWorktreeRegistry(context.Background(), base, func() error {
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		ready := make(chan error, 1)
		go func() { _, err := addWorktree(ctx, home, base, "waiting"); ready <- err }()
		target := filepath.Join(home, "worktrees", "waiting")
		eventually(t, func() bool { _, err := os.Lstat(target); return err == nil })
		// Holding this base's registration does not delay an independent base.
		otherCtx, stop := context.WithTimeout(context.Background(), time.Second)
		defer stop()
		if err := withWorktreeRegistry(otherCtx, other, func() error { return nil }); err != nil {
			return err
		}
		cancel()
		select {
		case err := <-ready:
			if !errors.Is(err, context.Canceled) {
				return fmt.Errorf("expected canceled waiting checkout: %v", err)
			}
		case <-time.After(time.Second):
			return errors.New("waiting checkout did not cancel")
		}
		if _, err := os.Lstat(target); !os.IsNotExist(err) {
			return errors.New("canceled checkout retained its reserved directory")
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}
