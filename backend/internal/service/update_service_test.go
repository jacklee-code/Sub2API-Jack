//go:build unit

package service

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

type updateServiceCacheStub struct {
	data string
}

func (s *updateServiceCacheStub) GetUpdateInfo(context.Context) (string, error) {
	if s.data == "" {
		return "", errors.New("cache miss")
	}
	return s.data, nil
}

func (s *updateServiceCacheStub) SetUpdateInfo(_ context.Context, data string, _ time.Duration) error {
	s.data = data
	return nil
}

type updateServiceGitHubClientStub struct {
	release        *GitHubRelease
	recentReleases []*GitHubRelease
	recentErr      error
}

func (s *updateServiceGitHubClientStub) FetchLatestRelease(context.Context, string) (*GitHubRelease, error) {
	return s.release, nil
}

func (s *updateServiceGitHubClientStub) FetchRecentReleases(context.Context, string, int) ([]*GitHubRelease, error) {
	return s.recentReleases, s.recentErr
}

func (s *updateServiceGitHubClientStub) DownloadFile(context.Context, string, string, int64) error {
	panic("DownloadFile should not be called when no update is available")
}

func (s *updateServiceGitHubClientStub) FetchChecksumFile(context.Context, string) ([]byte, error) {
	panic("FetchChecksumFile should not be called when no update is available")
}

func TestUpdateServicePerformUpdateNoUpdateReturnsSentinel(t *testing.T) {
	svc := NewUpdateService(
		&updateServiceCacheStub{},
		&updateServiceGitHubClientStub{
			release: &GitHubRelease{
				TagName: "v0.1.132",
				Name:    "v0.1.132",
			},
		},
		"0.1.132",
		"release",
	)

	err := svc.PerformUpdate(context.Background())

	require.Error(t, err)
	require.True(t, errors.Is(err, ErrNoUpdateAvailable))
	require.ErrorIs(t, err, ErrNoUpdateAvailable)
}

func newRollbackTestService(current string, releases []*GitHubRelease) *UpdateService {
	return NewUpdateService(
		&updateServiceCacheStub{},
		&updateServiceGitHubClientStub{recentReleases: releases},
		current,
		"release",
	)
}

func TestUpdateServiceListRollbackVersionsFiltersAndCaps(t *testing.T) {
	releases := []*GitHubRelease{
		{TagName: "v0.1.148", PublishedAt: "2026-07-09T00:00:00Z"},                       // newer than current: excluded
		{TagName: "v0.1.147", PublishedAt: "2026-07-08T00:00:00Z"},                       // current: excluded
		{TagName: "v0.1.146-rc1", PublishedAt: "2026-07-07T12:00:00Z", Prerelease: true}, // prerelease: excluded
		{TagName: "v0.1.146", PublishedAt: "2026-07-07T00:00:00Z"},
		{TagName: "v0.1.145", PublishedAt: "2026-07-06T00:00:00Z", Draft: true}, // draft: excluded
		{TagName: "v0.1.144", PublishedAt: "2026-07-05T00:00:00Z"},
		{TagName: "v0.1.144", PublishedAt: "2026-07-05T00:00:00Z"}, // duplicate: excluded
		{TagName: "v0.1.143", PublishedAt: "2026-07-04T00:00:00Z"},
		{TagName: "v0.1.142", PublishedAt: "2026-07-03T00:00:00Z"}, // beyond cap of 3: excluded
	}
	svc := newRollbackTestService("0.1.147", releases)

	versions, err := svc.ListRollbackVersions(context.Background())

	require.NoError(t, err)
	require.Len(t, versions, 3)
	require.Equal(t, "0.1.146", versions[0].Version)
	require.Equal(t, "0.1.144", versions[1].Version)
	require.Equal(t, "0.1.143", versions[2].Version)
}

func TestUpdateServiceListRollbackVersionsSortsUnorderedInput(t *testing.T) {
	releases := []*GitHubRelease{
		{TagName: "v0.1.144"},
		{TagName: "v0.1.146"},
		{TagName: "v0.1.145"},
	}
	svc := newRollbackTestService("0.1.147", releases)

	versions, err := svc.ListRollbackVersions(context.Background())

	require.NoError(t, err)
	require.Len(t, versions, 3)
	require.Equal(t, "0.1.146", versions[0].Version)
	require.Equal(t, "0.1.145", versions[1].Version)
	require.Equal(t, "0.1.144", versions[2].Version)
}

func TestUpdateServiceListRollbackVersionsEmptyWhenNoneOlder(t *testing.T) {
	releases := []*GitHubRelease{
		{TagName: "v0.1.147"},
		{TagName: "v0.1.148"},
	}
	svc := newRollbackTestService("0.1.147", releases)

	versions, err := svc.ListRollbackVersions(context.Background())

	require.NoError(t, err)
	require.Empty(t, versions)
}

func TestUpdateServiceListRollbackVersionsPropagatesFetchError(t *testing.T) {
	svc := NewUpdateService(
		&updateServiceCacheStub{},
		&updateServiceGitHubClientStub{recentErr: errors.New("github unavailable")},
		"0.1.147",
		"release",
	)

	_, err := svc.ListRollbackVersions(context.Background())

	require.Error(t, err)
	require.Contains(t, err.Error(), "github unavailable")
}

func TestUpdateServiceRollbackToVersionRejectsDisallowedTargets(t *testing.T) {
	releases := []*GitHubRelease{
		{TagName: "v0.1.148"},
		{TagName: "v0.1.147"},
		{TagName: "v0.1.146"},
		{TagName: "v0.1.145"},
		{TagName: "v0.1.144"},
		{TagName: "v0.1.143"},
		{TagName: "v0.1.142"},
	}
	svc := newRollbackTestService("0.1.147", releases)

	for _, target := range []string{
		"",         // empty
		"0.1.147",  // current version
		"v0.1.147", // current version with prefix
		"0.1.148",  // newer than current
		"0.1.142",  // older than the 3 most recent
		"9.9.9",    // nonexistent
	} {
		err := svc.RollbackToVersion(context.Background(), target)
		require.ErrorIs(t, err, ErrRollbackVersionNotAllowed, "target %q should be rejected", target)
	}
}

func TestUpdateServiceRollbackToVersionAcceptsVPrefix(t *testing.T) {
	// No platform asset in the release: the target passes the allowlist check
	// and fails later at asset lookup, proving the version itself was accepted.
	releases := []*GitHubRelease{
		{TagName: "v0.1.147"},
		{TagName: "v0.1.146"},
	}
	svc := newRollbackTestService("0.1.147", releases)

	err := svc.RollbackToVersion(context.Background(), "v0.1.146")

	require.Error(t, err)
	require.NotErrorIs(t, err, ErrRollbackVersionNotAllowed)
	require.Contains(t, err.Error(), "no compatible release found")
}

type downloadableGitHubClientStub struct {
	updateServiceGitHubClientStub
	archiveBytes []byte
	archiveName  string
	manifest     JackReleaseManifest
}

func (s *downloadableGitHubClientStub) DownloadFile(_ context.Context, _, dest string, _ int64) error {
	return os.WriteFile(dest, s.archiveBytes, 0o600)
}

func (s *downloadableGitHubClientStub) FetchChecksumFile(_ context.Context, url string) ([]byte, error) {
	if strings.HasSuffix(url, "/jack-release.json") {
		return json.Marshal(s.manifest)
	}
	sum := sha256.Sum256(s.archiveBytes)
	return []byte(fmt.Sprintf("%s  %s\n", hex.EncodeToString(sum[:]), s.archiveName)), nil
}

func buildTarGzWithBinary(t *testing.T, name string, payload []byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	gzw := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gzw)
	require.NoError(t, tw.WriteHeader(&tar.Header{
		Name:     name,
		Mode:     0o755,
		Size:     int64(len(payload)),
		Typeflag: tar.TypeReg,
	}))
	_, err := tw.Write(payload)
	require.NoError(t, err)
	require.NoError(t, tw.Close())
	require.NoError(t, gzw.Close())
	return buf.Bytes()
}

func buildZipWithBinary(t *testing.T, name string, payload []byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	w, err := zw.Create(name)
	require.NoError(t, err)
	_, err = w.Write(payload)
	require.NoError(t, err)
	require.NoError(t, zw.Close())
	return buf.Bytes()
}

func TestUpdateServiceExtractBinarySupportsTarGzAndZip(t *testing.T) {
	svc := NewUpdateService(&updateServiceCacheStub{}, &updateServiceGitHubClientStub{}, "0.1.0", "release")
	dir := t.TempDir()

	t.Run("tar.gz extraction", func(t *testing.T) {
		archivePath := filepath.Join(dir, "sub2api_linux_amd64.tar.gz")
		require.NoError(t, os.WriteFile(archivePath, buildTarGzWithBinary(t, "sub2api", []byte("tar-binary")), 0o600))
		dest := filepath.Join(dir, "out-tar")
		require.NoError(t, svc.extractBinary(archivePath, dest))
		got, err := os.ReadFile(dest)
		require.NoError(t, err)
		require.Equal(t, []byte("tar-binary"), got)
	})

	t.Run("windows zip extraction", func(t *testing.T) {
		archivePath := filepath.Join(dir, "sub2api_windows_amd64.zip")
		require.NoError(t, os.WriteFile(archivePath, buildZipWithBinary(t, "sub2api.exe", []byte("zip-binary")), 0o600))
		dest := filepath.Join(dir, "out-zip.exe")
		require.NoError(t, svc.extractBinary(archivePath, dest))
		got, err := os.ReadFile(dest)
		require.NoError(t, err)
		require.Equal(t, []byte("zip-binary"), got)
	})

	t.Run("zip path traversal rejected", func(t *testing.T) {
		archivePath := filepath.Join(dir, "evil.zip")
		require.NoError(t, os.WriteFile(archivePath, buildZipWithBinary(t, "../sub2api", []byte("evil")), 0o600))
		dest := filepath.Join(dir, "out-evil")
		require.ErrorContains(t, svc.extractBinary(archivePath, dest), "path traversal")
	})
}

func newDownloadableJackRelease(t *testing.T, version string, payload []byte) *downloadableGitHubClientStub {
	t.Helper()
	oldRuntime := JackRuntimeID
	t.Cleanup(func() { JackRuntimeID = oldRuntime })
	JackRuntimeID = "test-runtime"
	archiveName := fmt.Sprintf("sub2api_%s_%s_%s.tar.gz", version, runtime.GOOS, runtime.GOARCH)
	baseURL := "https://github.com/" + githubRepo + "/releases/download/v" + version + "/"
	release := &GitHubRelease{TagName: "v" + version}
	for _, name := range []string{archiveName, "checksums.txt", "jack-release.json"} {
		release.Assets = append(release.Assets, GitHubAsset{Name: name, BrowserDownloadURL: baseURL + name})
	}
	return &downloadableGitHubClientStub{
		archiveBytes:                  buildTarGzWithBinary(t, "sub2api", payload),
		archiveName:                   archiveName,
		manifest:                      JackReleaseManifest{Format: 1, Version: version, UpstreamVersion: jackBase(version), RuntimeID: JackRuntimeID, SchemaEpoch: 1},
		updateServiceGitHubClientStub: updateServiceGitHubClientStub{release: release, recentReleases: []*GitHubRelease{release}},
	}
}

func TestUpdateServicePerformUpdateRejectsUnverifiedBinaryAndPreservesCurrent(t *testing.T) {
	dir := t.TempDir()
	exePath := filepath.Join(dir, "sub2api")
	originalBytes := []byte("original-valid-binary")
	require.NoError(t, os.WriteFile(exePath, originalBytes, 0o755))

	gh := newDownloadableJackRelease(t, "0.2.0-jack.2", []byte("corrupted-or-wrong-arch-payload-that-is-not-a-valid-executable-at-all"))
	svc := NewUpdateService(&updateServiceCacheStub{}, gh, "0.2.0-jack.1", "release")
	svc.executablePathFn = func() (string, error) { return exePath, nil }
	// Use real production verifier: badPayload is neither ELF/Mach-O/PE nor runnable.
	err := svc.PerformUpdate(context.Background())
	require.ErrorContains(t, err, "binary verification failed")

	// Original binary must remain completely untouched and no stale backup created.
	afterBytes, readErr := os.ReadFile(exePath)
	require.NoError(t, readErr)
	require.Equal(t, originalBytes, afterBytes)
	_, backupErr := os.Stat(exePath + ".backup")
	require.True(t, os.IsNotExist(backupErr))
}

func TestUpdateServicePerformUpdateAndImmediateRollbackUsesCanonicalExePath(t *testing.T) {
	exePath := filepath.Join(t.TempDir(), "sub2api")
	original, updated := []byte("installed"), []byte("updated")
	require.NoError(t, os.WriteFile(exePath, original, 0o755))
	gh := newDownloadableJackRelease(t, "0.2.0-jack.2", updated)
	svc := NewUpdateService(&updateServiceCacheStub{}, gh, "0.2.0-jack.1", "release")
	svc.executablePathFn = func() (string, error) { return exePath, nil }
	read := func(path string) []byte {
		data, err := os.ReadFile(path)
		require.NoError(t, err)
		return data
	}
	var events []string
	svc.verifyBinaryFn = func(_ context.Context, path string) error {
		events = append(events, "verify "+string(read(path)))
		return nil
	}
	svc.beforeUpdate = func(context.Context) error {
		events = append(events, "backup "+string(read(exePath)))
		return nil
	}

	ctx := context.Background()
	require.NoError(t, svc.PerformUpdate(ctx))
	require.Equal(t, updated, read(exePath))
	require.Equal(t, original, read(exePath+".backup"))
	require.Error(t, svc.Rollback(), "raw backup must not bypass Jack compatibility checks")

	// Select an eligible release before restarting, while the old inode is still running.
	svc.currentVersion = "0.2.0-jack.2"
	svc.githubClient = newDownloadableJackRelease(t, "0.2.0-jack.1", original)
	require.NoError(t, svc.RollbackToVersion(ctx, "0.2.0-jack.1"))
	require.Equal(t, original, read(exePath))
	require.Equal(t, updated, read(exePath+".backup"))
	require.Equal(t, []string{"verify updated", "backup installed", "verify installed", "backup updated"}, events)
}
