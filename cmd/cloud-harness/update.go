package main

import (
	"archive/tar"
	"archive/zip"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"
)

const defaultUpdateRepo = "BrianOGG/cloud-harness"

type updateStatus struct {
	CurrentVersion  string `json:"current_version"`
	LatestVersion   string `json:"latest_version"`
	UpdateAvailable bool   `json:"update_available"`
	InstallKind     string `json:"install_kind"`
	AssetName       string `json:"asset_name,omitempty"`
	Updated         bool   `json:"updated"`
	RestartRequired bool   `json:"restart_required"`
}

type updateAsset struct {
	name        string
	url         string
	checksumURL string
}

func cmdUpdate(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("update", flag.ContinueOnError)
	fs.SetOutput(stderr)
	checkOnly := fs.Bool("check", false, "only check for an update")
	assumeYes := fs.Bool("yes", false, "install without asking")
	jsonOutput := fs.Bool("json", false, "print machine-readable status")
	target := fs.String("target", "", "installed executable or app path (for update tooling)")
	repo := fs.String("repo", defaultUpdateRepo, "GitHub owner/repository")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if fs.NArg() != 0 {
		_, _ = fmt.Fprintln(stderr, "update takes no positional arguments")
		return 2
	}
	if runtime.GOOS == "windows" {
		_, _ = fmt.Fprintln(stderr, "update is not supported on Windows; download the latest release archive manually")
		return 1
	}

	if runtime.GOOS == "darwin" && runtime.GOARCH != "arm64" {
		_, _ = fmt.Fprintln(stderr, "macOS updates require Apple silicon and the arm64 build")
		return 1
	}

	targetPath, err := updateTargetPath(*target)
	if err != nil {
		_, _ = fmt.Fprintf(stderr, "locate installed program: %v\n", err)
		return 1
	}
	kind := "cli"
	if runtime.GOOS == "darwin" && appBundlePath(targetPath) != "" {
		kind = "macos-app"
	}
	status, asset, err := checkForUpdate(*repo, targetPath, kind)
	if err != nil {
		_, _ = fmt.Fprintf(stderr, "check update: %v\n", err)
		return 1
	}
	writeStatus := func() {
		if *jsonOutput {
			body, _ := json.MarshalIndent(status, "", "  ")
			_, _ = fmt.Fprintln(stdout, string(body))
		}
	}
	if *checkOnly {
		writeStatus()
		if !*jsonOutput {
			if status.UpdateAvailable {
				_, _ = fmt.Fprintf(stdout, "cloud-harness %s is available (current %s)\n", status.LatestVersion, status.CurrentVersion)
			} else {
				_, _ = fmt.Fprintf(stdout, "cloud-harness %s is up to date\n", status.CurrentVersion)
			}
		}
		return 0
	}
	if !status.UpdateAvailable {
		writeStatus()
		if !*jsonOutput {
			_, _ = fmt.Fprintf(stdout, "cloud-harness %s is up to date\n", status.CurrentVersion)
		}
		return 0
	}
	if !*assumeYes {
		_, _ = fmt.Fprintf(stdout, "Install cloud-harness %s over %s? [y/N] ", status.LatestVersion, status.CurrentVersion)
		var reply string
		_, _ = fmt.Fscanln(stdin, &reply)
		if strings.ToLower(strings.TrimSpace(reply)) != "y" {
			_, _ = fmt.Fprintln(stdout, "update cancelled")
			return 0
		}
	}
	if err := installUpdate(asset, targetPath, kind); err != nil {
		_, _ = fmt.Fprintf(stderr, "install update: %v\n", err)
		return 1
	}
	status.Updated = true
	status.RestartRequired = kind == "macos-app"
	writeStatus()
	if !*jsonOutput {
		if status.RestartRequired {
			_, _ = fmt.Fprintf(stdout, "updated to %s; restart Cloud Harness to use the new version\n", status.LatestVersion)
		} else {
			_, _ = fmt.Fprintf(stdout, "updated to %s\n", status.LatestVersion)
		}
	}
	return 0
}

func updateTargetPath(flagValue string) (string, error) {
	path := flagValue
	if path == "" {
		executable, err := os.Executable()
		if err != nil {
			return "", err
		}
		path = executable
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		return "", err
	}
	if resolved, err := filepath.EvalSymlinks(abs); err == nil {
		abs = resolved
	}
	return abs, nil
}

var updateLatestEndpoint = func(repo string) string {
	return "https://github.com/" + repo + "/releases/latest"
}

func updateHTTPClient() *http.Client {
	return &http.Client{
		Timeout: 90 * time.Second,
		CheckRedirect: func(req *http.Request, _ []*http.Request) error {
			if req.URL.Scheme == "https" {
				return nil
			}
			if req.URL.Scheme == "http" && isLoopbackUpdateHost(req.URL.Hostname()) {
				return nil
			}
			return errors.New("update download redirected to a non-HTTPS URL")
		},
	}
}

func checkForUpdate(repo, targetPath, kind string) (updateStatus, updateAsset, error) {
	status := updateStatus{CurrentVersion: version, InstallKind: kind}
	endpoint := updateLatestEndpoint(repo)
	client := updateHTTPClient()
	response, err := client.Get(endpoint)
	if err != nil {
		return status, updateAsset{}, err
	}
	_, _ = io.Copy(io.Discard, io.LimitReader(response.Body, 64<<10))
	_ = response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return status, updateAsset{}, fmt.Errorf("GitHub release lookup returned %s", response.Status)
	}
	tag, err := releaseTagFromURL(response.Request.URL)
	if err != nil {
		return status, updateAsset{}, err
	}
	latest := strings.TrimPrefix(strings.TrimSpace(tag), "v")
	if latest == "" {
		return status, updateAsset{}, errors.New("GitHub release tag is empty")
	}
	status.LatestVersion = latest
	if compareReleaseVersions(version, latest) >= 0 {
		return status, updateAsset{}, nil
	}
	assetName := wantedUpdateAsset(kind)
	assetURL := updateAssetURL(repo, endpoint, tag, assetName)
	checksumURL := updateAssetURL(repo, endpoint, tag, "checksums.txt")
	status.UpdateAvailable = true
	status.AssetName = assetName
	return status, updateAsset{name: assetName, url: assetURL, checksumURL: checksumURL}, nil
}

func releaseTagFromURL(final *url.URL) (string, error) {
	if final == nil {
		return "", errors.New("GitHub release lookup did not produce a final URL")
	}
	escapedPath := final.EscapedPath()
	marker := "/releases/tag/"
	at := strings.Index(escapedPath, marker)
	if at < 0 {
		return "", fmt.Errorf("GitHub release lookup ended at %s instead of a release tag", escapedPath)
	}
	escaped := strings.Trim(strings.TrimPrefix(escapedPath[at:], marker), "/")
	if escaped == "" {
		return "", fmt.Errorf("GitHub release tag path %q is invalid", escapedPath)
	}
	tag, err := url.PathUnescape(escaped)
	if err != nil {
		return "", fmt.Errorf("decode release tag: %w", err)
	}
	return tag, nil
}

func updateAssetURL(repo, endpoint, tag, name string) string {
	origin := "https://github.com"
	if parsed, err := url.Parse(endpoint); err == nil && parsed.Scheme != "" && parsed.Host != "" {
		origin = parsed.Scheme + "://" + parsed.Host
	}
	return origin + "/" + repo + "/releases/download/" + url.PathEscape(tag) + "/" + url.PathEscape(name)
}

func isLoopbackUpdateHost(host string) bool {
	return host == "localhost" || host == "127.0.0.1" || host == "::1"
}

func wantedUpdateAsset(kind string) string {
	if kind == "macos-app" {
		return "Cloud-Harness-macOS-arm64.zip"
	}
	return "cloud-harness-" + runtime.GOOS + "-" + runtime.GOARCH + ".tar.gz"
}

func installUpdate(asset updateAsset, targetPath, kind string) error {
	client := updateHTTPClient()
	checksumBody, err := downloadToMemory(client, asset.checksumURL)
	if err != nil {
		return fmt.Errorf("download checksums: %w", err)
	}
	want, err := checksumFor(string(checksumBody), asset.name)
	if err != nil {
		return err
	}
	archive, err := downloadToFile(client, asset.url)
	if err != nil {
		return fmt.Errorf("download %s: %w", asset.name, err)
	}
	defer func() { _ = os.Remove(archive) }()
	got, err := fileSHA256(archive)
	if err != nil {
		return err
	}
	if !strings.EqualFold(got, want) {
		return fmt.Errorf("%s checksum mismatch: got %s, want %s", asset.name, got, want)
	}
	if kind == "macos-app" {
		return installMacAppUpdate(archive, targetPath)
	}
	return installCLIUpdate(archive, targetPath)
}

func downloadToMemory(client *http.Client, url string) ([]byte, error) {
	response, err := client.Get(url)
	if err != nil {
		return nil, err
	}
	defer func() { _ = response.Body.Close() }()
	if response.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("download returned %s", response.Status)
	}
	return io.ReadAll(io.LimitReader(response.Body, 4<<20))
}

func downloadToFile(client *http.Client, url string) (string, error) {
	response, err := client.Get(url)
	if err != nil {
		return "", err
	}
	defer func() { _ = response.Body.Close() }()
	if response.StatusCode != http.StatusOK {
		return "", fmt.Errorf("download returned %s", response.Status)
	}
	file, err := os.CreateTemp("", "cloud-harness-update-*")
	if err != nil {
		return "", err
	}
	name := file.Name()
	if _, err := io.Copy(file, response.Body); err != nil {
		_ = file.Close()
		_ = os.Remove(name)
		return "", err
	}
	if err := file.Close(); err != nil {
		_ = os.Remove(name)
		return "", err
	}
	return name, nil
}

func checksumFor(index, name string) (string, error) {
	for _, line := range strings.Split(index, "\n") {
		fields := strings.Fields(line)
		if len(fields) >= 2 && fields[len(fields)-1] == name {
			if _, err := hex.DecodeString(fields[0]); len(fields[0]) == 64 && err == nil {
				return fields[0], nil
			}
		}
	}
	return "", fmt.Errorf("checksums.txt has no entry for %s", name)
}

func fileSHA256(path string) (string, error) {
	file, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer func() { _ = file.Close() }()
	hash := sha256.New()
	if _, err := io.Copy(hash, file); err != nil {
		return "", err
	}
	return hex.EncodeToString(hash.Sum(nil)), nil
}

func installCLIUpdate(archivePath, targetPath string) error {
	archive, err := os.Open(archivePath)
	if err != nil {
		return err
	}
	defer func() { _ = archive.Close() }()
	gzipReader, err := gzip.NewReader(archive)
	if err != nil {
		return err
	}
	defer func() { _ = gzipReader.Close() }()
	tarReader := tar.NewReader(gzipReader)
	for {
		header, err := tarReader.Next()
		if errors.Is(err, io.EOF) {
			return errors.New("archive contains no cloud-harness binary")
		}
		if err != nil {
			return err
		}
		if header.Typeflag != tar.TypeReg || filepath.Base(header.Name) != "cloud-harness" {
			continue
		}
		dir := filepath.Dir(targetPath)
		temp, err := os.CreateTemp(dir, ".cloud-harness-update-*")
		if err != nil {
			return err
		}
		tempName := temp.Name()
		if _, err := io.Copy(temp, tarReader); err != nil {
			_ = temp.Close()
			_ = os.Remove(tempName)
			return err
		}
		if err := temp.Close(); err != nil {
			_ = os.Remove(tempName)
			return err
		}
		if err := os.Chmod(tempName, 0o755); err != nil {
			_ = os.Remove(tempName)
			return err
		}
		if err := os.Rename(tempName, targetPath); err != nil {
			_ = os.Remove(tempName)
			return err
		}
		return nil
	}
}

func installMacAppUpdate(archivePath, targetPath string) error {
	return replaceMacApp(archivePath, targetPath, func(bundle string) error {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		return exec.CommandContext(ctx, "/usr/bin/codesign", "--verify", "--deep", "--strict", bundle).Run()
	})
}

func replaceMacApp(archivePath, targetPath string, verify func(string) error) error {
	bundle := appBundlePath(targetPath)
	if bundle == "" {
		return fmt.Errorf("%s is not inside a .app bundle", targetPath)
	}
	staging, err := os.MkdirTemp(filepath.Dir(bundle), ".cloud-harness-app-update-*")
	if err != nil {
		return err
	}
	defer func() { _ = os.RemoveAll(staging) }()
	if err := unzipSafely(archivePath, staging); err != nil {
		return err
	}
	updated := filepath.Join(staging, "Cloud Harness.app")
	if info, err := os.Stat(updated); err != nil || !info.IsDir() {
		return errors.New("zip archive does not contain Cloud Harness.app")
	}
	for _, executable := range []string{
		filepath.Join(updated, "Contents", "MacOS", "CloudHarness"),
		filepath.Join(updated, "Contents", "Helpers", "cloud-harness"),
	} {
		if err := os.Chmod(executable, 0o755); err != nil {
			return fmt.Errorf("restore executable permission: %w", err)
		}
	}
	if err := verify(updated); err != nil {
		return fmt.Errorf("verify app signature: %w", err)
	}
	backup := bundle + ".backup-" + strconv.FormatInt(time.Now().UnixNano(), 10)
	if err := os.Rename(bundle, backup); err != nil {
		return fmt.Errorf("move current app aside: %w", err)
	}
	if err := os.Rename(updated, bundle); err != nil {
		_ = os.Rename(backup, bundle)
		return fmt.Errorf("install updated app: %w", err)
	}
	if err := os.RemoveAll(backup); err != nil {
		return fmt.Errorf("installed, but could not remove backup app: %w", err)
	}
	return nil
}

func appBundlePath(path string) string {
	clean := filepath.Clean(path)
	if strings.HasSuffix(clean, ".app") {
		return clean
	}
	volume := filepath.VolumeName(clean)
	rest := strings.TrimPrefix(clean, volume)
	absolute := strings.HasPrefix(rest, string(filepath.Separator))
	parts := strings.Split(rest, string(filepath.Separator))
	var prefix []string
	for _, part := range parts {
		if part == "" {
			continue
		}
		prefix = append(prefix, part)
		if strings.HasSuffix(part, ".app") {
			joined := volume
			if absolute {
				joined += string(filepath.Separator)
			}
			joined += filepath.Join(prefix...)
			return joined
		}
	}
	return ""
}

func unzipSafely(archivePath, destination string) error {
	reader, err := zip.OpenReader(archivePath)
	if err != nil {
		return err
	}
	defer func() { _ = reader.Close() }()
	root, err := filepath.Abs(destination)
	if err != nil {
		return err
	}
	for _, entry := range reader.File {
		name := filepath.Clean(filepath.FromSlash(entry.Name))
		if filepath.IsAbs(name) || name == ".." || strings.HasPrefix(name, ".."+string(filepath.Separator)) {
			return fmt.Errorf("unsafe zip path %q", entry.Name)
		}
		target := filepath.Join(root, name)
		if target != root && !strings.HasPrefix(target, root+string(filepath.Separator)) {
			return fmt.Errorf("unsafe zip path %q", entry.Name)
		}
		mode := entry.FileInfo().Mode()
		if entry.FileInfo().IsDir() {
			if err := os.MkdirAll(target, mode); err != nil {
				return err
			}
			continue
		}
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			return err
		}
		if mode&os.ModeSymlink != 0 {
			source, err := entry.Open()
			if err != nil {
				return err
			}
			linkTarget, err := io.ReadAll(io.LimitReader(source, 4096))
			_ = source.Close()
			if err != nil {
				return err
			}
			_ = os.Remove(target)
			if err := os.Symlink(string(linkTarget), target); err != nil {
				return err
			}
			continue
		}
		source, err := entry.Open()
		if err != nil {
			return err
		}
		output, err := os.OpenFile(target, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, mode)
		if err != nil {
			_ = source.Close()
			return err
		}
		_, copyErr := io.Copy(output, source)
		closeErr := output.Close()
		_ = source.Close()
		if copyErr != nil {
			return copyErr
		}
		if closeErr != nil {
			return closeErr
		}
	}
	return nil
}

func compareReleaseVersions(current, latest string) int {
	current = normalizeReleaseVersion(current)
	latest = normalizeReleaseVersion(latest)
	currentBase, currentPre := splitReleaseVersion(current)
	latestBase, latestPre := splitReleaseVersion(latest)
	currentParts := releaseVersionParts(currentBase)
	latestParts := releaseVersionParts(latestBase)
	for i := 0; i < 3; i++ {
		if currentParts[i] < latestParts[i] {
			return -1
		}
		if currentParts[i] > latestParts[i] {
			return 1
		}
	}
	if currentPre == latestPre {
		return 0
	}
	if currentPre == "" {
		return 1
	}
	if latestPre == "" {
		return -1
	}
	// Compare numeric suffixes naturally, including rc2 versus rc10.
	for currentPre != "" && latestPre != "" {
		a := strings.TrimLeft(currentPre, "0123456789")
		b := strings.TrimLeft(latestPre, "0123456789")
		if a != currentPre && b != latestPre {
			left := strings.TrimLeft(strings.TrimSuffix(currentPre, a), "0")
			right := strings.TrimLeft(strings.TrimSuffix(latestPre, b), "0")
			if len(left) != len(right) {
				return len(left) - len(right)
			}
			if left != right {
				return strings.Compare(left, right)
			}
			currentPre, latestPre = a, b
			continue
		}
		if currentPre[0] != latestPre[0] {
			break
		}
		currentPre, latestPre = currentPre[1:], latestPre[1:]
	}
	return strings.Compare(currentPre, latestPre)
}

func normalizeReleaseVersion(value string) string {
	value = strings.TrimSpace(value)
	value = strings.TrimPrefix(value, "cloud-harness")
	value = strings.TrimSpace(value)
	value = strings.TrimPrefix(value, "v")
	if at := strings.Index(value, "+"); at >= 0 {
		value = value[:at]
	}
	return value
}

func splitReleaseVersion(value string) (string, string) {
	base, pre, found := strings.Cut(value, "-")
	if !found {
		return value, ""
	}
	return base, pre
}

func releaseVersionParts(base string) [3]int {
	parts := strings.Split(base, ".")
	var out [3]int
	for i := 0; i < len(parts) && i < 3; i++ {
		value, _ := strconv.Atoi(parts[i])
		out[i] = value
	}
	return out
}
