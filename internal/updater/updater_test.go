package updater

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// canonicalTempDir returns a symlink-free temp dir so archive staging checks
// accept fixtures on macOS (/var symlink) and Windows short-name temp paths.
func canonicalTempDir(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	if resolved, err := filepath.EvalSymlinks(dir); err == nil {
		return resolved
	}
	return dir
}

type localAssetTransport struct {
	base   http.RoundTripper
	server string
}

func (t localAssetTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	if r.URL.Hostname() == "github.com" {
		c := r.Clone(r.Context())
		u := *r.URL
		u.Scheme = "http"
		u.Host = strings.TrimPrefix(t.server, "http://")
		c.URL = &u
		return t.base.RoundTrip(c)
	}
	return t.base.RoundTrip(r)
}
func localAssetClient(s *httptest.Server) *http.Client {
	return &http.Client{Transport: localAssetTransport{http.DefaultTransport, s.URL}}
}

func TestCompareVersionsAndIsNewer(t *testing.T) {
	cases := []struct {
		a, b string
		want int
	}{
		{"v0.1.0", "v0.1.0", 0},
		{"0.1.0", "v0.1.0", 0},
		{"v0.1.0", "v0.2.0", -1},
		{"v0.10.0", "v0.2.0", 1},
		{"v1.0.0-beta.1", "v1.0.0", -1},
		{"v1.0.0-alpha.2", "v1.0.0-beta.1", -1},
		{"v1.0.0-rc.2", "v1.0.0-rc.10", -1},
		{"v1.0.0-fork", "v1.0.0", 1},
		{"v1.0.0", "v1.0.0-fork", -1},
		{"v1.0.0-fork", "v1.0.0-rc.1", 1},
		{"v1.0.0-fork", "v1.0.0-fork", 0},
		{"v1.0.0-fork", "v1.0.1-alpha.1", -1},
		{"dev", "v0.1.0", -1},
		{"", "v0.1.0", -1},
	}
	for _, tc := range cases {
		if got := CompareVersions(tc.a, tc.b); got != tc.want {
			t.Errorf("CompareVersions(%q, %q) = %d, want %d", tc.a, tc.b, got, tc.want)
		}
	}

	if !IsNewer("v0.1.0", "v0.1.1") {
		t.Fatalf("expected v0.1.1 newer than v0.1.0")
	}
	if !IsNewer("v0.1.0", "v0.1.0-fork") {
		t.Fatalf("expected v0.1.0-fork newer than v0.1.0")
	}
	if IsNewer("v0.2.0", "v0.1.9") {
		t.Fatalf("expected v0.1.9 not newer than v0.2.0")
	}
	if !IsDevVersion("dev") || IsDevVersion("v0.2.0") {
		t.Fatalf("unexpected IsDevVersion results")
	}
}

func TestExpectedAssetNameAndParseSHA256Sums(t *testing.T) {
	if got := ExpectedAssetName("v0.3.0", "darwin", "arm64"); got != "Cove-v0.3.0-macos-arm64.zip" {
		t.Fatalf("unexpected darwin asset name: %q", got)
	}
	if got := ExpectedAssetName("v0.3.0", "linux", "amd64"); got != "Cove-v0.3.0-linux-amd64.tar.gz" {
		t.Fatalf("unexpected linux asset name: %q", got)
	}
	if got := ExpectedAssetName("v0.3.0", "windows", "amd64"); got != "Cove-v0.3.0-windows-amd64.zip" {
		t.Fatalf("unexpected windows asset name: %q", got)
	}

	sumA := strings.Repeat("a", 64)
	sumB := strings.Repeat("b", 64)
	content := fmt.Sprintf("%s  Cove-v0.3.0-macos-arm64.zip\n%s *Cove-v0.3.0-linux-amd64.tar.gz\n", sumA, sumB)

	got, ok := ParseSHA256Sums(content, "Cove-v0.3.0-macos-arm64.zip")
	if !ok || got != sumA {
		t.Fatalf("ParseSHA256Sums macos = (%q, %v), want (%q, true)", got, ok, sumA)
	}
	got, ok = ParseSHA256Sums(content, "Cove-v0.3.0-linux-amd64.tar.gz")
	if !ok || got != sumB {
		t.Fatalf("ParseSHA256Sums linux = (%q, %v), want (%q, true)", got, ok, sumB)
	}
	if _, ok := ParseSHA256Sums(content, "missing.zip"); ok {
		t.Fatalf("expected missing.zip not found")
	}
}

func TestCheckDownloadVerifyAndStageMacOSBundle(t *testing.T) {
	// Create a synthetic zip containing Cove.app/Contents/MacOS/Cove.
	zipBytes := buildSyntheticZip(t, map[string]string{
		"Cove.app/Contents/Info.plist": "<plist/>",
		"Cove.app/Contents/MacOS/Cove": "#!/bin/sh\necho updated\n",
	})
	sumBytes := sha256.Sum256(zipBytes)
	sumHex := hex.EncodeToString(sumBytes[:])
	assetName := "Cove-v0.2.0-macos-arm64.zip"

	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/repos/example/cove/releases/latest":
			_ = json.NewEncoder(w).Encode(ghRelease{
				TagName: "v0.2.0",
				Name:    "Cove v0.2.0",
				Body:    "## Highlights\n- In-app auto updater",
				HTMLURL: srv.URL + "/releases/tag/v0.2.0",
				Assets: []ghAsset{
					{
						Name:               assetName,
						Size:               int64(len(zipBytes)),
						BrowserDownloadURL: "https://github.com/download/" + assetName,
					},
					{
						Name:               ChecksumAssetName,
						BrowserDownloadURL: "https://github.com/download/" + ChecksumAssetName,
					},
				},
			})
		case "/download/" + assetName:
			_, _ = w.Write(zipBytes)
		case "/download/" + ChecksumAssetName:
			_, _ = fmt.Fprintf(w, "%s  %s\n", sumHex, assetName)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	client := &Client{
		Repo:       "example/cove",
		APIBase:    srv.URL,
		HTTPClient: localAssetClient(srv),
		GOOS:       "darwin",
		GOARCH:     "arm64",
	}

	res, err := client.Check(context.Background(), "v0.1.0")
	if err != nil {
		t.Fatalf("Check: %v", err)
	}
	if !res.UpdateAvailable || res.Release == nil || res.Release.Version != "v0.2.0" {
		t.Fatalf("unexpected CheckResult: %+v", res)
	}
	if res.Release.AssetName != assetName || res.Release.ChecksumURL == "" {
		t.Fatalf("expected matched macOS asset and checksum URL, got %+v", res.Release)
	}

	var maxDownloaded int64
	destDir := filepath.Join(canonicalTempDir(t), "updates")
	archivePath, err := client.DownloadAndVerify(context.Background(), res.Release, destDir, func(downloaded, total int64) {
		if downloaded > maxDownloaded {
			maxDownloaded = downloaded
		}
	})
	if err != nil {
		t.Fatalf("DownloadAndVerify: %v", err)
	}
	if maxDownloaded != int64(len(zipBytes)) {
		t.Fatalf("expected progress=%d, got %d", len(zipBytes), maxDownloaded)
	}

	// Stage for a simulated running .app bundle.
	fakeExec := filepath.Join(canonicalTempDir(t), "Cove.app", "Contents", "MacOS", "Cove")
	staged, err := StageUpdate(archivePath, res.Release.Version, fakeExec)
	if err != nil {
		t.Fatalf("StageUpdate: %v", err)
	}
	defer os.RemoveAll(staged.StageDir)

	if !staged.IsBundle || filepath.Base(staged.NewPath) != "Cove.app" {
		t.Fatalf("expected staged macOS .app bundle, got %+v", staged)
	}
	if filepath.Base(staged.TargetPath) != "Cove.app" {
		t.Fatalf("expected target Cove.app, got %q", staged.TargetPath)
	}
}

func TestDownloadAndVerifyRejectsChecksumMismatch(t *testing.T) {
	payload := []byte("corrupted archive bytes")
	wrongSum := strings.Repeat("0", 64)
	assetName := "Cove-v0.2.0-linux-amd64.tar.gz"

	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/download/" + assetName:
			_, _ = w.Write(payload)
		case "/download/" + ChecksumAssetName:
			_, _ = fmt.Fprintf(w, "%s  %s\n", wrongSum, assetName)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	client := &Client{
		HTTPClient: localAssetClient(srv),
		GOOS:       "linux",
		GOARCH:     "amd64",
	}
	rel := &Release{
		Version:     "v0.2.0",
		AssetName:   assetName,
		AssetURL:    "https://github.com/download/" + assetName,
		ChecksumURL: "https://github.com/download/" + ChecksumAssetName,
	}
	if _, err := client.DownloadAndVerify(context.Background(), rel, filepath.Join(t.TempDir(), "updates"), nil); err == nil || !strings.Contains(err.Error(), "SHA-256 verification failed") {
		t.Fatalf("expected SHA-256 verification error, got %v", err)
	}
}

func TestCheckHandles404NoReleaseYet(t *testing.T) {
	srv := httptest.NewServer(http.NotFoundHandler())
	defer srv.Close()

	client := &Client{
		Repo:       "example/cove",
		APIBase:    srv.URL,
		HTTPClient: srv.Client(),
	}
	res, err := client.Check(context.Background(), "v0.1.0")
	if err != nil {
		t.Fatalf("expected nil error on 404, got %v", err)
	}
	if !res.NoReleaseYet || res.UpdateAvailable {
		t.Fatalf("expected NoReleaseYet=true and UpdateAvailable=false, got %+v", res)
	}
}

func TestStageUpdateTarGzAndDetectAppBundle(t *testing.T) {
	bundle, ok := DetectAppBundle("/Applications/Cove.app/Contents/MacOS/Cove")
	if want := filepath.FromSlash("/Applications/Cove.app"); !ok || bundle != want {
		t.Fatalf("DetectAppBundle = (%q, %v), want (%q, true)", bundle, ok, want)
	}
	if _, ok := DetectAppBundle("/usr/local/bin/cove"); ok {
		t.Fatalf("expected /usr/local/bin/cove not to be detected as .app bundle")
	}

	archiveDir := canonicalTempDir(t)
	if err := os.Chmod(archiveDir, 0o700); err != nil {
		t.Fatal(err)
	}
	tarPath := filepath.Join(archiveDir, "Cove-v0.2.0-linux-amd64.tar.gz")
	writeSyntheticTarGz(t, tarPath, "cove", "#!/bin/sh\necho ok\n")

	fakeBin := filepath.Join(canonicalTempDir(t), "cove")
	staged, err := StageUpdate(tarPath, "v0.2.0", fakeBin)
	if err != nil {
		t.Fatalf("StageUpdate tar.gz: %v", err)
	}
	defer os.RemoveAll(staged.StageDir)

	if staged.IsBundle || filepath.Base(staged.NewPath) != "cove" {
		t.Fatalf("expected standalone binary stage, got %+v", staged)
	}
}

func buildSyntheticZip(t *testing.T, files map[string]string) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for name, body := range files {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatalf("zip create %s: %v", name, err)
		}
		if _, err := w.Write([]byte(body)); err != nil {
			t.Fatalf("zip write %s: %v", name, err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatalf("zip close: %v", err)
	}
	return buf.Bytes()
}

func writeSyntheticTarGz(t *testing.T, path, name, body string) {
	t.Helper()
	f, err := os.Create(path)
	if err != nil {
		t.Fatalf("create tar.gz: %v", err)
	}
	defer f.Close()
	gz := gzip.NewWriter(f)
	tw := tar.NewWriter(gz)
	hdr := &tar.Header{
		Name: name,
		Mode: 0o755,
		Size: int64(len(body)),
	}
	if err := tw.WriteHeader(hdr); err != nil {
		t.Fatalf("tar header: %v", err)
	}
	if _, err := tw.Write([]byte(body)); err != nil {
		t.Fatalf("tar body: %v", err)
	}
	if err := tw.Close(); err != nil {
		t.Fatalf("tar close: %v", err)
	}
	if err := gz.Close(); err != nil {
		t.Fatalf("gzip close: %v", err)
	}
}
