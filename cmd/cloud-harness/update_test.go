package main

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestUpdateInstallsCLIAsset(t *testing.T) {
	assetName := "cloud-harness-" + runtime.GOOS + "-" + runtime.GOARCH + ".tar.gz"
	updatedBinary := []byte("updated cloud-harness binary\n")
	archive := updateTestTarGz(t, "cloud-harness", updatedBinary)
	sum := sha256.Sum256(archive)
	checksums := hex.EncodeToString(sum[:]) + "  " + assetName + "\n"

	var server *httptest.Server
	server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		tagPath := "/BrianOGG/cloud-harness/releases/tag/v0.0.1"
		downloadPrefix := "/BrianOGG/cloud-harness/releases/download/v0.0.1/"
		switch {
		case r.URL.Path == "/latest":
			http.Redirect(w, r, server.URL+tagPath, http.StatusFound)
		case r.URL.Path == tagPath:
			_, _ = io.WriteString(w, "<html>release</html>")
		case r.URL.Path == downloadPrefix+assetName:
			_, _ = w.Write(archive)
		case r.URL.Path == downloadPrefix+"checksums.txt":
			_, _ = io.WriteString(w, checksums)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	previous := updateLatestEndpoint
	updateLatestEndpoint = func(string) string { return server.URL + "/latest" }
	t.Cleanup(func() { updateLatestEndpoint = previous })

	target := filepath.Join(t.TempDir(), "cloud-harness")
	if err := os.WriteFile(target, []byte("old\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	var stdout, stderr bytes.Buffer
	code := MainWithIO([]string{"update", "--yes", "--json", "--target", target}, strings.NewReader(""), &stdout, &stderr)
	if code != 0 {
		t.Fatalf("update code=%d stdout=%s stderr=%s", code, stdout.String(), stderr.String())
	}
	var status updateStatus
	if err := json.Unmarshal(stdout.Bytes(), &status); err != nil {
		t.Fatalf("status json: %v\n%s", err, stdout.String())
	}
	if !status.UpdateAvailable || !status.Updated || status.RestartRequired || status.LatestVersion != "0.0.1" || status.AssetName != assetName {
		t.Fatalf("status=%+v", status)
	}
	got, err := os.ReadFile(target)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, updatedBinary) {
		t.Fatalf("updated binary=%q, want %q", got, updatedBinary)
	}
	if info, err := os.Stat(target); err != nil || info.Mode().Perm() != 0o755 {
		t.Fatalf("target mode=%v err=%v", info.Mode(), err)
	}
}

func TestInstallMacAppUpdateReplacesBundle(t *testing.T) {
	root := t.TempDir()
	target := filepath.Join(root, "Cloud Harness.app")
	helper := filepath.Join(target, "Contents", "Helpers", "cloud-harness")
	if err := os.MkdirAll(filepath.Dir(helper), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(helper, []byte("old helper"), 0o755); err != nil {
		t.Fatal(err)
	}

	var archive bytes.Buffer
	zipWriter := zip.NewWriter(&archive)
	for name, body := range map[string]string{
		"Cloud Harness.app/Contents/Helpers/cloud-harness": "new helper",
		"Cloud Harness.app/Contents/MacOS/CloudHarness":    "new app",
	} {
		entry, err := zipWriter.CreateHeader(&zip.FileHeader{Name: name, Method: zip.Deflate})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := entry.Write([]byte(body)); err != nil {
			t.Fatal(err)
		}
	}
	if err := zipWriter.Close(); err != nil {
		t.Fatal(err)
	}
	archivePath := filepath.Join(root, "update.zip")
	if err := os.WriteFile(archivePath, archive.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}

	if got := appBundlePath(helper); got != target {
		t.Fatalf("appBundlePath=%q, want %q", got, target)
	}
	if err := replaceMacApp(archivePath, helper, func(string) error { return os.ErrInvalid }); err == nil {
		t.Fatal("accepted invalid signature")
	}
	if err := replaceMacApp(archivePath, helper, func(string) error { return nil }); err != nil {
		t.Fatal(err)
	}
	body, err := os.ReadFile(helper)
	if err != nil {
		t.Fatal(err)
	}
	if string(body) != "new helper" {
		t.Fatalf("helper=%q", body)
	}
	matches, err := filepath.Glob(target + ".backup-*")
	if err != nil || len(matches) != 0 {
		t.Fatalf("backup leftovers=%v err=%v", matches, err)
	}
}

func TestReleaseTagFromURLDecodesOnce(t *testing.T) {
	for _, test := range []struct {
		raw  string
		want string
	}{
		{"https://github.com/BrianOGG/cloud-harness/releases/tag/v0.0.1", "v0.0.1"},
		{"https://github.com/BrianOGG/cloud-harness/releases/tag/release%2F0.0.1", "release/0.0.1"},
		{"https://github.com/BrianOGG/cloud-harness/releases/tag/v0.0.1%25beta", "v0.0.1%beta"},
	} {
		parsed, err := url.Parse(test.raw)
		if err != nil {
			t.Fatal(err)
		}
		got, err := releaseTagFromURL(parsed)
		if err != nil || got != test.want {
			t.Errorf("releaseTagFromURL(%q)=%q,%v; want %q", test.raw, got, err, test.want)
		}
	}
}

func TestCompareReleaseVersions(t *testing.T) {
	for _, test := range []struct {
		current, latest string
		want            int
	}{
		{"0.0.1-dev", "0.0.1", -1},
		{"0.0.1+abc123", "0.0.1", 0},
		{"0.0.1", "0.0.2", -1},
		{"0.0.2", "0.0.1", 1},
		{"v0.1.0", "0.0.9", 1},
	} {
		if got := compareReleaseVersions(test.current, test.latest); got != test.want {
			t.Errorf("compareReleaseVersions(%q,%q)=%d, want %d", test.current, test.latest, got, test.want)
		}
	}
}

func updateTestTarGz(t *testing.T, name string, body []byte) []byte {
	t.Helper()
	var out bytes.Buffer
	gzipWriter := gzip.NewWriter(&out)
	tarWriter := tar.NewWriter(gzipWriter)
	if err := tarWriter.WriteHeader(&tar.Header{Name: name, Mode: 0o755, Size: int64(len(body)), Typeflag: tar.TypeReg}); err != nil {
		t.Fatal(err)
	}
	if _, err := tarWriter.Write(body); err != nil {
		t.Fatal(err)
	}
	if err := tarWriter.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gzipWriter.Close(); err != nil {
		t.Fatal(err)
	}
	return out.Bytes()
}
