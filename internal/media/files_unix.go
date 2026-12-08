//go:build darwin || linux

package media

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/sys/unix"
)

// Anchor all operations to an already opened directory. Reject symlinks in
// every component, including ancestors that changed after scope establishment.
func openWorkspace(path string) (*os.File, error) {
	if !filepath.IsAbs(path) || filepath.Clean(path) != path || strings.IndexByte(path, 0) >= 0 {
		return nil, ErrInvalid
	}
	const flags = unix.O_DIRECTORY | unix.O_NOFOLLOW | unix.O_RDONLY | unix.O_CLOEXEC
	fd, err := unix.Open("/", flags, 0)
	if err != nil {
		return nil, err
	}
	for _, name := range strings.Split(strings.TrimPrefix(path, "/"), "/") {
		if name == "" {
			continue
		}
		next, err := unix.Openat(fd, name, flags, 0)
		unix.Close(fd)
		if err != nil {
			return nil, err
		}
		fd = next
	}
	return os.NewFile(uintptr(fd), path), nil
}

func sameWorkspace(path string, original *os.File) bool {
	current, err := openWorkspace(path)
	if err != nil {
		return false
	}
	defer current.Close()
	a, err := current.Stat()
	if err != nil {
		return false
	}
	b, err := original.Stat()
	return err == nil && os.SameFile(a, b)
}

func lockManager(home string) (*os.File, error) {
	dir := filepath.Join(home, "media")
	if err := os.MkdirAll(dir, 0700); err != nil {
		return nil, err
	}
	fd, err := unix.Open(filepath.Join(dir, ".worker.lock"), unix.O_CREAT|unix.O_CLOEXEC|unix.O_NOFOLLOW|unix.O_RDWR, 0600)
	if err != nil {
		return nil, err
	}
	if err = unix.Flock(fd, unix.LOCK_EX|unix.LOCK_NB); err != nil {
		unix.Close(fd)
		return nil, err
	}
	return os.NewFile(uintptr(fd), "local image worker lock"), nil
}

func publish(dir *os.File, id string, b []byte) error {
	name := artifactName(id)
	suffix, err := jobID("", "")
	if err != nil {
		return err
	}
	tmp := ".harness-image-" + suffix + ".tmp"
	dfd := int(dir.Fd())
	fd, err := unix.Openat(dfd, tmp, unix.O_CREAT|unix.O_EXCL|unix.O_CLOEXEC|unix.O_NOFOLLOW|unix.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	defer unix.Unlinkat(dfd, tmp, 0)
	f := os.NewFile(uintptr(fd), tmp)
	if _, err = f.Write(b); err == nil {
		err = f.Sync()
	}
	closeErr := f.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	// A concurrent file or symlink at the final name must never be overwritten.
	if !sameWorkspace(dir.Name(), dir) {
		return ErrInvalid
	}
	if err := renameNew(dfd, tmp, name); err != nil {
		return err
	}
	return dir.Sync()
}

func verifiedArtifact(workspace, id, expected string) (*os.File, error) {
	dir, err := openWorkspace(workspace)
	if err != nil {
		return nil, ErrNotFound
	}
	defer dir.Close()
	fd, err := unix.Openat(int(dir.Fd()), artifactName(id), unix.O_RDONLY|unix.O_CLOEXEC|unix.O_NOFOLLOW|unix.O_NONBLOCK, 0)
	if err != nil {
		return nil, ErrNotFound
	}
	file := os.NewFile(uintptr(fd), artifactName(id))
	var st unix.Stat_t
	if unix.Fstat(fd, &st) != nil || st.Mode&unix.S_IFMT != unix.S_IFREG || st.Nlink != 1 || st.Size <= 0 || st.Size > maxPNG {
		file.Close()
		return nil, ErrNotFound
	}
	h := sha256.New()
	n, err := io.Copy(h, io.LimitReader(file, maxPNG+1))
	if err != nil || n != st.Size || hex.EncodeToString(h.Sum(nil)) != expected {
		file.Close()
		return nil, ErrNotFound
	}
	if _, err = file.Seek(0, io.SeekStart); err != nil {
		file.Close()
		return nil, errors.New("cannot rewind image")
	}
	return file, nil
}
