// Package harnesses discovers native coding CLIs and manages explicit onboarding.
package harnesses

import (
	"archive/tar"
	"archive/zip"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"crypto/sha512"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"hash"
	"io"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

const (
	googleReleases = "https://antigravity-cli-auto-updater-974169037036.us-central1.run.app"
	claudeReleases = "https://downloads.claude.ai/claude-code-releases"
	maxArtifact    = 768 << 20
)

type artifact struct {
	version, address, checksum, member string
}

func allowedDownload(address string) bool {
	u, err := url.Parse(address)
	if err != nil || u.Scheme != "https" || u.User != nil || u.Port() != "" {
		return false
	}
	switch u.Hostname() {
	case "antigravity-cli-auto-updater-974169037036.us-central1.run.app", "downloads.claude.ai", "api.github.com", "github.com", "release-assets.githubusercontent.com", "objects.githubusercontent.com":
		return true
	case "storage.googleapis.com":
		return strings.HasPrefix(u.Path, "/antigravity-public/") || strings.HasPrefix(u.Path, "/claude-code-dist-")
	}
	return false
}

var downloadClient = &http.Client{Timeout: 8 * time.Minute, CheckRedirect: func(r *http.Request, via []*http.Request) error {
	if len(via) > 5 || !allowedDownload(r.URL.String()) {
		return errors.New("unexpected installer redirect")
	}
	return nil
}}

func download(ctx context.Context, address string) (io.ReadCloser, error) {
	if !allowedDownload(address) {
		return nil, errors.New("unknown installer source")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "harness-router/native-installer")
	res, err := downloadClient.Do(req)
	if err != nil {
		return nil, errors.New("could not contact native CLI release service")
	}
	if res.StatusCode != 200 {
		res.Body.Close()
		return nil, fmt.Errorf("native CLI release service returned HTTP %d", res.StatusCode)
	}
	return res.Body, nil
}

func metadata(ctx context.Context, address string) ([]byte, error) {
	r, err := download(ctx, address)
	if err != nil {
		return nil, err
	}
	defer r.Close()
	b, err := io.ReadAll(io.LimitReader(r, (4<<20)+1))
	if len(b) > 4<<20 {
		return nil, errors.New("installer metadata exceeds limit")
	}
	return b, err
}

func release(ctx context.Context, kind, system, arch string) (artifact, error) {
	var a artifact
	if (arch != "amd64" && arch != "arm64") || (system != "darwin" && system != "linux" && system != "windows") {
		return a, errors.New("native CLI unavailable on this platform")
	}
	switch kind {
	case "antigravity":
		platform := system + "_" + arch
		if system == "linux" && musl(arch) {
			platform += "_musl"
		}
		b, err := metadata(ctx, googleReleases+"/manifests/"+platform+".json")
		if err != nil {
			return a, err
		}
		var m struct{ Version, URL, SHA512 string }
		if json.Unmarshal(b, &m) != nil {
			return a, errors.New("invalid Antigravity manifest")
		}
		a = artifact{version: m.Version, address: m.URL, checksum: m.SHA512}
		if strings.HasSuffix(m.URL, ".tar.gz") {
			a.member = "antigravity"
		}
	case "claude":
		b, err := metadata(ctx, claudeReleases+"/stable")
		if err != nil {
			return a, err
		}
		v := strings.TrimSpace(string(b))
		if !versionRE.MatchString(v) {
			return a, errors.New("invalid Claude release version")
		}
		platform := system + "-" + map[string]string{"arm64": "arm64", "amd64": "x64"}[arch]
		if system == "windows" {
			platform = "win32-" + strings.TrimPrefix(platform, "windows-")
		}
		if system == "linux" && musl(arch) {
			platform += "-musl"
		}
		b, err = metadata(ctx, claudeReleases+"/"+v+"/manifest.json")
		if err != nil {
			return a, err
		}
		var m struct {
			Platforms map[string]struct{ Checksum string }
		}
		if json.Unmarshal(b, &m) != nil {
			return a, errors.New("invalid Claude manifest")
		}
		name := "claude"
		if system == "windows" {
			name += ".exe"
		}
		a = artifact{version: v, address: claudeReleases + "/" + v + "/" + platform + "/" + name, checksum: m.Platforms[platform].Checksum}
	case "codex":
		b, err := metadata(ctx, "https://api.github.com/repos/openai/codex/releases/latest")
		if err != nil {
			return a, err
		}
		var m struct {
			Tag    string `json:"tag_name"`
			Assets []struct {
				Name, Digest string
				URL          string `json:"browser_download_url"`
			}
		}
		if json.Unmarshal(b, &m) != nil {
			return a, errors.New("invalid Codex release manifest")
		}
		member := "codex-" + map[string]string{"arm64": "aarch64", "amd64": "x86_64"}[arch] + "-" + map[string]string{"darwin": "apple-darwin", "linux": "unknown-linux-musl", "windows": "pc-windows-msvc.exe"}[system]
		extension := ".tar.gz"
		if system == "windows" {
			extension = ".zip"
		}
		for _, asset := range m.Assets {
			if asset.Name == member+extension {
				a = artifact{strings.TrimPrefix(m.Tag, "rust-v"), asset.URL, strings.TrimPrefix(asset.Digest, "sha256:"), member}
				break
			}
		}
	default:
		return a, errors.New("this harness has no reviewed installer")
	}
	decoded, err := hex.DecodeString(a.checksum)
	if err != nil || (len(decoded) != sha256.Size && len(decoded) != sha512.Size) || !versionRE.MatchString(a.version) || !allowedDownload(a.address) {
		return artifact{}, errors.New("release has no verified artifact for this platform")
	}
	return a, nil
}

func musl(arch string) bool {
	name := map[string]string{"arm64": "aarch64", "amd64": "x86_64"}[arch]
	_, err := os.Stat("/lib/ld-musl-" + name + ".so.1")
	return err == nil
}

func copyBounded(w io.Writer, r io.Reader) error {
	n, err := io.Copy(w, io.LimitReader(r, maxArtifact+1))
	if err != nil {
		return err
	}
	if n == 0 || n > maxArtifact {
		return errors.New("invalid native executable size")
	}
	return nil
}

// Extract just the named binary into an already-open file, ignoring archive paths.
func unpack(a artifact, archive *os.File, dest io.Writer) error {
	if _, err := archive.Seek(0, 0); err != nil {
		return err
	}
	if a.member == "" {
		return copyBounded(dest, archive)
	}
	if strings.HasSuffix(a.address, ".zip") {
		st, err := archive.Stat()
		if err != nil {
			return err
		}
		z, err := zip.NewReader(archive, st.Size())
		if err != nil {
			return err
		}
		for _, f := range z.File {
			if path.Clean(f.Name) == a.member && f.Mode().IsRegular() {
				r, err := f.Open()
				if err != nil {
					return err
				}
				defer r.Close()
				return copyBounded(dest, r)
			}
		}
	} else {
		g, err := gzip.NewReader(archive)
		if err != nil {
			return err
		}
		defer g.Close()
		t := tar.NewReader(io.LimitReader(g, maxArtifact+1))
		for {
			h, err := t.Next()
			if err == io.EOF {
				break
			}
			if err != nil {
				return err
			}
			if path.Clean(h.Name) == a.member && h.FileInfo().Mode().IsRegular() {
				return copyBounded(dest, t)
			}
		}
	}
	return errors.New("native binary missing from verified archive")
}

func install(ctx context.Context, home, kind string) (string, error) {
	a, err := release(ctx, kind, runtime.GOOS, runtime.GOARCH)
	if err != nil {
		return "", err
	}
	dir := filepath.Join(home, "native", "bin")
	if err = os.MkdirAll(dir, 0700); err != nil {
		return "", err
	}
	body, err := download(ctx, a.address)
	if err != nil {
		return "", err
	}
	defer body.Close()
	pack, err := os.CreateTemp(dir, ".download-")
	if err != nil {
		return "", err
	}
	defer os.Remove(pack.Name())
	defer pack.Close()
	var sum hash.Hash = sha256.New()
	if len(a.checksum) == 128 {
		sum = sha512.New()
	}
	if err = copyBounded(io.MultiWriter(pack, sum), body); err != nil {
		return "", err
	}
	if !strings.EqualFold(hex.EncodeToString(sum.Sum(nil)), a.checksum) {
		return "", errors.New("native release checksum mismatch")
	}
	f, err := os.CreateTemp(dir, ".install-")
	if err != nil {
		return "", err
	}
	defer os.Remove(f.Name())
	if err = unpack(a, pack, f); err == nil {
		err = f.Chmod(0700)
	}
	if err == nil {
		err = f.Sync()
	}
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return "", err
	}
	dest := filepath.Join(dir, executableName(kind))
	// Refuse replacement and publish atomically even if an external installer raced us.
	if err = os.Link(f.Name(), dest); err != nil {
		return "", err
	}
	return dest, nil
}
