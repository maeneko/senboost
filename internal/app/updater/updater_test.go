package updater

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/maeneko/senboost/internal/contract"
)

func sha256Hex(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

// fakeGitHub serves the releases API and release asset files for tests.
type fakeGitHub struct {
	mu       sync.Mutex
	serve    func(base string) (int, []apiRelease)
	files    map[string][]byte
	header   http.Header
	lastPath string
	apiCount int

	// gateAPI blocks releases responses until closed; gateFile blocks one
	// named asset file until gate is closed.
	gateAPI  chan struct{}
	gateFile string
	gate     chan struct{}
}

func (f *fakeGitHub) Start(t *testing.T) *httptest.Server {
	t.Helper()
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/repos/") {
			f.mu.Lock()
			f.header = r.Header.Clone()
			f.lastPath = r.URL.RequestURI()
			f.apiCount++
			gate := f.gateAPI
			f.mu.Unlock()
			if gate != nil {
				<-gate
			}
			f.mu.Lock()
			status, releases := 200, []apiRelease(nil)
			if f.serve != nil {
				status, releases = f.serve(srv.URL)
			}
			f.mu.Unlock()
			if status != http.StatusOK {
				w.WriteHeader(status)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(releases)
			return
		}
		if strings.HasPrefix(r.URL.Path, "/files/") {
			name := strings.TrimPrefix(r.URL.Path, "/files/")
			f.mu.Lock()
			data, ok := f.files[name]
			blockFile := f.gateFile == name
			gate := f.gate
			f.mu.Unlock()
			if blockFile && gate != nil {
				<-gate
			}
			if !ok {
				http.NotFound(w, r)
				return
			}
			_, _ = w.Write(data)
			return
		}
		http.NotFound(w, r)
	}))
	t.Cleanup(srv.Close)
	return srv
}

func (f *fakeGitHub) setServe(fn func(base string) (int, []apiRelease)) {
	f.mu.Lock()
	f.serve = fn
	f.mu.Unlock()
}

type eventLog struct {
	mu     sync.Mutex
	events []contract.UpdateState
}

func (l *eventLog) add(s contract.UpdateState) {
	l.mu.Lock()
	l.events = append(l.events, s)
	l.mu.Unlock()
}

func (l *eventLog) list() []contract.UpdateState {
	l.mu.Lock()
	defer l.mu.Unlock()
	return append([]contract.UpdateState(nil), l.events...)
}

type launchLog struct {
	mu    sync.Mutex
	paths []string
	err   error
}

func (l *launchLog) launch(path string) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.err != nil {
		return l.err
	}
	l.paths = append(l.paths, path)
	return nil
}

func (l *launchLog) list() []string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return append([]string(nil), l.paths...)
}

type testEnv struct {
	u        *Updater
	gh       *fakeGitHub
	events   *eventLog
	launches *launchLog
	tempDir  string
}

var fixedNow = time.Date(2026, 12, 26, 10, 30, 0, 0, time.UTC)

func newEnv(t *testing.T, platform, current string, gh *fakeGitHub) *testEnv {
	t.Helper()
	srv := gh.Start(t)
	events := &eventLog{}
	launches := &launchLog{}
	tempDir := t.TempDir()
	u := New(Config{
		CurrentVersion: current,
		Platform:       platform,
		APIBaseURL:     srv.URL,
		Client:         srv.Client(),
		TempDir:        tempDir,
		Now:            func() time.Time { return fixedNow },
		Emit:           events.add,
		ValidateURL:    func(*url.URL) error { return nil },
		Launch:         launches.launch,
	})
	return &testEnv{u: u, gh: gh, events: events, launches: launches, tempDir: tempDir}
}

func installAsset(base, name string, size int64) apiAsset {
	return apiAsset{Name: name, BrowserDownloadURL: base + "/files/" + name, Size: size}
}

func release(tag string, assets ...apiAsset) apiRelease {
	return apiRelease{
		TagName:     tag,
		Name:        "SenBoost " + tag,
		Body:        "Changes in " + tag,
		HTMLURL:     "https://github.com/maeneko/senboost/releases/tag/" + tag,
		PublishedAt: "2026-12-20T09:00:00Z",
		Assets:      assets,
	}
}

func checksumFile(hash, line string) []byte {
	return []byte(hash + "  " + line + "\n")
}

func waitForState(t *testing.T, u *Updater, status contract.UpdateStatus) contract.UpdateState {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if s := u.State(); s.Status == status {
			return s
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("state %q not reached, last state %+v", status, u.State())
	return contract.UpdateState{}
}

func TestCheckSelectsHighestNewerStableRelease(t *testing.T) {
	payload := []byte("installer")
	hash := sha256Hex(payload)
	gh := &fakeGitHub{
		files: map[string][]byte{
			"SenBoost-Setup.exe": payload,
			"SHA256SUMS.txt":     checksumFile(hash, "build/windows/nsis/SenBoost-Setup.exe"),
		},
	}
	var newestRelease apiRelease
	gh.serve = func(base string) (int, []apiRelease) {
		draft := release("v9.0.0", installAsset(base, "SenBoost-Setup.exe", 9))
		draft.Draft = true
		pre := release("v8.0.0", installAsset(base, "SenBoost-Setup.exe", 8))
		pre.Prerelease = true
		old := release("0.6.2", installAsset(base, "SenBoost-Setup.exe", 6))
		current := release("v1.0.0", installAsset(base, "SenBoost-Setup.exe", 1))
		newer := release("v1.1.0", installAsset(base, "SenBoost-Setup.exe", 10))
		newest := release("1.2.0",
			installAsset(base, "SenBoost-Setup.run", 11),
			installAsset(base, "SenBoost-Setup.exe", int64(len(payload))),
			installAsset(base, "SHA256SUMS.txt", 50),
		)
		newest.Body = strings.Repeat("я", 2500)
		newestRelease = newest
		nightly := release("nightly", installAsset(base, "SenBoost-Setup.exe", 1))
		return http.StatusOK, []apiRelease{draft, pre, old, current, newer, newest, nightly}
	}
	env := newEnv(t, "windows", "1.0.0", gh)

	snap := env.u.Check(context.Background())

	if snap.Status != contract.UpdateAvailable {
		t.Fatalf("status = %q, want available (%+v)", snap.Status, snap)
	}
	if snap.Latest != "1.2.0" {
		t.Errorf("latest = %q, want 1.2.0", snap.Latest)
	}
	if !snap.CanInstall || snap.AssetName != "SenBoost-Setup.exe" || snap.AssetSize != int64(len(payload)) {
		t.Errorf("asset fields = %+v", snap)
	}
	if snap.Code != "" || snap.Message != "" {
		t.Errorf("unexpected code/message: %q %q", snap.Code, snap.Message)
	}
	if snap.CheckedAt != "2026-12-26T10:30:00Z" {
		t.Errorf("checkedAt = %q", snap.CheckedAt)
	}
	if snap.ReleaseURL != newestRelease.HTMLURL || snap.PublishedAt != newestRelease.PublishedAt {
		t.Errorf("release metadata = %q %q", snap.ReleaseURL, snap.PublishedAt)
	}
	if got := len([]rune(snap.Notes)); got != maxReleaseNotes+1 {
		t.Errorf("notes length = %d, want %d", got, maxReleaseNotes+1)
	}
	if snap.Percent != 0 || snap.Downloaded != 0 {
		t.Errorf("progress fields not zero: %+v", snap)
	}

	env.gh.mu.Lock()
	header := env.gh.header
	path := env.gh.lastPath
	env.gh.mu.Unlock()
	if header.Get("Accept") != "application/vnd.github+json" {
		t.Errorf("Accept = %q", header.Get("Accept"))
	}
	if header.Get("X-GitHub-Api-Version") != "2022-11-28" {
		t.Errorf("X-GitHub-Api-Version = %q", header.Get("X-GitHub-Api-Version"))
	}
	if header.Get("User-Agent") != "SenBoost/1.0.0" {
		t.Errorf("User-Agent = %q", header.Get("User-Agent"))
	}
	if path != "/repos/maeneko/senboost/releases?per_page=30" {
		t.Errorf("request path = %q", path)
	}

	events := env.events.list()
	if len(events) < 2 || events[0].Status != contract.UpdateChecking || events[len(events)-1].Status != contract.UpdateAvailable {
		t.Errorf("events = %+v", events)
	}
}

func TestCheckUpToDateSkipsOlderElectronTags(t *testing.T) {
	gh := &fakeGitHub{}
	gh.serve = func(base string) (int, []apiRelease) {
		draft := release("v2.0.0")
		draft.Draft = true
		pre := release("v3.0.0")
		pre.Prerelease = true
		return http.StatusOK, []apiRelease{
			draft,
			pre,
			release("v1.0.0"),
			release("0.6.2"),
			release("0.6.1"),
		}
	}
	env := newEnv(t, "windows", "1.0.0", gh)

	snap := env.u.Check(context.Background())
	if snap.Status != contract.UpdateUpToDate {
		t.Fatalf("status = %q, want uptodate (%+v)", snap.Status, snap)
	}
	if snap.Latest != "" || snap.CanInstall || snap.Code != "" {
		t.Errorf("unexpected fields: %+v", snap)
	}
	if snap.CheckedAt != "2026-12-26T10:30:00Z" {
		t.Errorf("checkedAt = %q", snap.CheckedAt)
	}
}

func TestCheckNewerReleaseWithoutPlatformAsset(t *testing.T) {
	cases := []struct {
		name     string
		platform string
		tag      string
		assets   func(base string) []apiAsset
		wantCode contract.Code
	}{
		{
			name:     "windows release has only linux asset",
			platform: "windows",
			tag:      "v1.1.0",
			assets: func(base string) []apiAsset {
				return []apiAsset{installAsset(base, "SenBoost-Setup.run", 10), installAsset(base, "SHA256SUMS.txt", 10)}
			},
			wantCode: contract.CodeUpdateNoAsset,
		},
		{
			name:     "macos has no build at all",
			platform: "darwin",
			tag:      "v1.1.0",
			assets: func(base string) []apiAsset {
				return []apiAsset{installAsset(base, "SenBoost-Setup.exe", 10), installAsset(base, "SHA256SUMS.txt", 10)}
			},
			wantCode: contract.CodeUpdateUnsupported,
		},
		{
			name:     "checksum asset missing",
			platform: "windows",
			tag:      "v1.1.0",
			assets: func(base string) []apiAsset {
				return []apiAsset{installAsset(base, "SenBoost-Setup.exe", 10)}
			},
			wantCode: contract.CodeUpdateNoChecksum,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			gh := &fakeGitHub{files: map[string][]byte{}}
			gh.serve = func(base string) (int, []apiRelease) {
				return http.StatusOK, []apiRelease{release(tc.tag, tc.assets(base)...)}
			}
			env := newEnv(t, tc.platform, "1.0.0", gh)
			snap := env.u.Check(context.Background())
			if snap.Status != contract.UpdateAvailable || snap.Latest != "1.1.0" {
				t.Fatalf("snap = %+v", snap)
			}
			if snap.CanInstall {
				t.Errorf("canInstall = true, want false")
			}
			if snap.Code != tc.wantCode {
				t.Errorf("code = %q, want %q", snap.Code, tc.wantCode)
			}
			if snap.Message == "" {
				t.Errorf("message is empty")
			}
			if err := env.u.StartUpdate(context.Background()); err == nil {
				t.Errorf("StartUpdate succeeded on a non-installable release")
			}
		})
	}
}

func TestCheckChecksumFileWithoutInstallerEntry(t *testing.T) {
	gh := &fakeGitHub{
		files: map[string][]byte{
			"SHA256SUMS.txt": checksumFile(strings.Repeat("a", 64), "bin/senboost.exe"),
		},
	}
	gh.serve = func(base string) (int, []apiRelease) {
		return http.StatusOK, []apiRelease{release("v1.1.0",
			installAsset(base, "SenBoost-Setup.exe", 10),
			installAsset(base, "SHA256SUMS.txt", 50),
		)}
	}
	env := newEnv(t, "windows", "1.0.0", gh)
	snap := env.u.Check(context.Background())
	if snap.Status != contract.UpdateAvailable || snap.CanInstall || snap.Code != contract.CodeUpdateNoChecksum {
		t.Fatalf("snap = %+v", snap)
	}
}

func TestCheckChecksumAcceptsPathStarAndWindowsSeparators(t *testing.T) {
	hash := strings.Repeat("b", 64)
	for name, data := range map[string][]byte{
		"path":    checksumFile(hash, "build/windows/nsis/SenBoost-Setup.exe"),
		"star":    checksumFile(hash, "*SenBoost-Setup.exe"),
		"winpath": []byte(hash + " *C:\\work\\out\\senboost-setup.EXE\r\n"),
	} {
		t.Run(name, func(t *testing.T) {
			gh := &fakeGitHub{
				files: map[string][]byte{"SHA256SUMS.txt": data},
			}
			gh.serve = func(base string) (int, []apiRelease) {
				return http.StatusOK, []apiRelease{release("v1.1.0",
					installAsset(base, "SenBoost-Setup.exe", 10),
					installAsset(base, "SHA256SUMS.txt", int64(len(data))),
				)}
			}
			env := newEnv(t, "windows", "1.0.0", gh)
			snap := env.u.Check(context.Background())
			if snap.Status != contract.UpdateAvailable || !snap.CanInstall {
				t.Fatalf("snap = %+v", snap)
			}
		})
	}
}

func TestCheckAPIErrorKeepsPreviousCheckedAt(t *testing.T) {
	gh := &fakeGitHub{}
	gh.serve = func(base string) (int, []apiRelease) {
		return http.StatusOK, []apiRelease{release("v1.0.0")}
	}
	env := newEnv(t, "windows", "1.0.0", gh)
	first := env.u.Check(context.Background())
	if first.Status != contract.UpdateUpToDate {
		t.Fatalf("first check = %+v", first)
	}

	gh.setServe(func(string) (int, []apiRelease) { return http.StatusInternalServerError, nil })
	second := env.u.Check(context.Background())
	if second.Status != contract.UpdateError || second.Code != contract.CodeUpdateAPI {
		t.Fatalf("second check = %+v", second)
	}
	if second.CheckedAt != first.CheckedAt {
		t.Errorf("checkedAt changed on error: %q -> %q", first.CheckedAt, second.CheckedAt)
	}
	if second.Message == "" {
		t.Errorf("message is empty")
	}
}

func TestCheckNetworkError(t *testing.T) {
	srv := httptest.NewServer(http.NotFoundHandler())
	srv.Close()
	u := New(Config{
		CurrentVersion: "1.0.0",
		Platform:       "windows",
		APIBaseURL:     srv.URL,
		Client:         srv.Client(),
		TempDir:        t.TempDir(),
	})
	snap := u.Check(context.Background())
	if snap.Status != contract.UpdateError || snap.Code != contract.CodeUpdateNetwork {
		t.Fatalf("snap = %+v", snap)
	}
	if snap.CheckedAt != "" {
		t.Errorf("checkedAt = %q, want empty", snap.CheckedAt)
	}
}

func TestDownloadVerifiesAndInstalls(t *testing.T) {
	payload := []byte(strings.Repeat("SenBoost installer payload ", 4096))
	hash := sha256Hex(payload)
	gh := &fakeGitHub{
		files: map[string][]byte{
			"SenBoost-Setup.exe": payload,
			"SHA256SUMS.txt":     checksumFile(hash, "build/windows/nsis/SenBoost-Setup.exe"),
		},
	}
	gh.serve = func(base string) (int, []apiRelease) {
		return http.StatusOK, []apiRelease{release("v1.1.0",
			installAsset(base, "SenBoost-Setup.exe", int64(len(payload))),
			installAsset(base, "SHA256SUMS.txt", 100),
		)}
	}
	env := newEnv(t, "windows", "1.0.0", gh)

	staleDir := filepath.Join(env.tempDir, tempSubdir)
	if err := os.MkdirAll(staleDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(staleDir, "stale.bin"), []byte("old"), 0o644); err != nil {
		t.Fatal(err)
	}

	if snap := env.u.Check(context.Background()); snap.Status != contract.UpdateAvailable || !snap.CanInstall {
		t.Fatalf("check = %+v", snap)
	}
	if err := env.u.Download(context.Background()); err != nil {
		t.Fatalf("Download: %v", err)
	}
	snap := env.u.State()
	if snap.Status != contract.UpdateReady || snap.Percent != 100 || snap.Downloaded != int64(len(payload)) {
		t.Fatalf("after download = %+v", snap)
	}
	if snap.Code != "" || snap.Message != "" || !snap.CanInstall {
		t.Errorf("after download code/message/canInstall = %+v", snap)
	}

	path := filepath.Join(staleDir, "SenBoost-Setup.exe")
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read downloaded file: %v", err)
	}
	if string(got) != string(payload) {
		t.Errorf("downloaded content differs")
	}
	if _, err := os.Stat(filepath.Join(staleDir, "stale.bin")); !os.IsNotExist(err) {
		t.Errorf("stale file was not cleaned: %v", err)
	}

	var sawDownloading, sawReady bool
	for _, ev := range env.events.list() {
		switch ev.Status {
		case contract.UpdateDownloading:
			sawDownloading = true
		case contract.UpdateReady:
			sawReady = true
		}
	}
	if !sawDownloading || !sawReady {
		t.Errorf("missing events: downloading=%v ready=%v", sawDownloading, sawReady)
	}

	if err := env.u.Install(); err != nil {
		t.Fatalf("Install: %v", err)
	}
	if env.u.State().Status != contract.UpdateInstalling {
		t.Fatalf("state after install = %+v", env.u.State())
	}
	launched := env.launches.list()
	if len(launched) != 1 || launched[0] != path {
		t.Errorf("launched = %v, want [%s]", launched, path)
	}
}

func TestDownloadChecksumMismatchDeletesFile(t *testing.T) {
	payload := []byte("tampered installer")
	wrongHash := sha256Hex([]byte("expected installer"))
	gh := &fakeGitHub{
		files: map[string][]byte{
			"SenBoost-Setup.exe": payload,
			"SHA256SUMS.txt":     checksumFile(wrongHash, "SenBoost-Setup.exe"),
		},
	}
	gh.serve = func(base string) (int, []apiRelease) {
		return http.StatusOK, []apiRelease{release("v1.1.0",
			installAsset(base, "SenBoost-Setup.exe", int64(len(payload))),
			installAsset(base, "SHA256SUMS.txt", 100),
		)}
	}
	env := newEnv(t, "windows", "1.0.0", gh)
	if snap := env.u.Check(context.Background()); snap.Status != contract.UpdateAvailable || !snap.CanInstall {
		t.Fatalf("check = %+v", snap)
	}
	err := env.u.Download(context.Background())
	if err == nil {
		t.Fatal("Download succeeded, want checksum error")
	}
	var pe *contract.Error
	if !errors.As(err, &pe) || pe.Code != contract.CodeUpdateChecksum {
		t.Fatalf("error = %v, want code %s", err, contract.CodeUpdateChecksum)
	}
	snap := env.u.State()
	if snap.Status != contract.UpdateError || snap.Code != contract.CodeUpdateChecksum || snap.CanInstall {
		t.Fatalf("state = %+v", snap)
	}
	if _, statErr := os.Stat(filepath.Join(env.tempDir, tempSubdir, "SenBoost-Setup.exe")); !os.IsNotExist(statErr) {
		t.Errorf("corrupted file was kept: %v", statErr)
	}
	if err := env.u.Install(); err == nil {
		t.Errorf("Install succeeded after a failed download")
	}
}

func TestDownloadHTTPFailure(t *testing.T) {
	hash := strings.Repeat("c", 64)
	gh := &fakeGitHub{
		files: map[string][]byte{
			"SHA256SUMS.txt": checksumFile(hash, "SenBoost-Setup.exe"),
		},
	}
	gh.serve = func(base string) (int, []apiRelease) {
		return http.StatusOK, []apiRelease{release("v1.1.0",
			installAsset(base, "SenBoost-Setup.exe", 10),
			installAsset(base, "SHA256SUMS.txt", 100),
		)}
	}
	env := newEnv(t, "windows", "1.0.0", gh)
	if snap := env.u.Check(context.Background()); snap.Status != contract.UpdateAvailable || !snap.CanInstall {
		t.Fatalf("check = %+v", snap)
	}
	err := env.u.Download(context.Background())
	var pe *contract.Error
	if !errors.As(err, &pe) || pe.Code != contract.CodeUpdateDownload {
		t.Fatalf("error = %v, want code %s", err, contract.CodeUpdateDownload)
	}
	if snap := env.u.State(); snap.Status != contract.UpdateError || snap.Code != contract.CodeUpdateDownload {
		t.Fatalf("state = %+v", snap)
	}
	if _, statErr := os.Stat(filepath.Join(env.tempDir, tempSubdir, "SenBoost-Setup.exe")); !os.IsNotExist(statErr) {
		t.Errorf("partial file was kept: %v", statErr)
	}
}

func TestLinuxDownloadUsesRunAsset(t *testing.T) {
	payload := []byte("#!/bin/sh\necho update\n")
	hash := sha256Hex(payload)
	gh := &fakeGitHub{
		files: map[string][]byte{
			"SenBoost-Setup.run": payload,
			"SHA256SUMS.txt":     checksumFile(hash, "dist/SenBoost-Setup.run"),
		},
	}
	gh.serve = func(base string) (int, []apiRelease) {
		return http.StatusOK, []apiRelease{release("v1.1.0",
			installAsset(base, "SenBoost-Setup.exe", 10),
			installAsset(base, "SenBoost-Setup.run", int64(len(payload))),
			installAsset(base, "SHA256SUMS.txt", 100),
		)}
	}
	env := newEnv(t, "linux", "1.0.0", gh)
	snap := env.u.Check(context.Background())
	if snap.Status != contract.UpdateAvailable || snap.AssetName != "SenBoost-Setup.run" || !snap.CanInstall {
		t.Fatalf("check = %+v", snap)
	}
	if err := env.u.Update(context.Background()); err != nil {
		t.Fatalf("Update: %v", err)
	}
	if env.u.State().Status != contract.UpdateInstalling {
		t.Fatalf("state = %+v", env.u.State())
	}
	path := filepath.Join(env.tempDir, tempSubdir, "SenBoost-Setup.run")
	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("stat run file: %v", err)
	}
	if runtime.GOOS != "windows" && info.Mode().Perm()&0o111 == 0 {
		t.Errorf("run file is not executable: %v", info.Mode())
	}
	if got := env.launches.list(); len(got) != 1 || got[0] != path {
		t.Errorf("launched = %v", got)
	}
}

func TestUpdateOnUpToDateFails(t *testing.T) {
	gh := &fakeGitHub{}
	gh.serve = func(base string) (int, []apiRelease) {
		return http.StatusOK, []apiRelease{release("v1.0.0")}
	}
	env := newEnv(t, "windows", "1.0.0", gh)
	env.u.Check(context.Background())
	err := env.u.Update(context.Background())
	var pe *contract.Error
	if !errors.As(err, &pe) || pe.Code != contract.CodeUpdateUnavailable {
		t.Fatalf("error = %v, want code %s", err, contract.CodeUpdateUnavailable)
	}
}

func TestStartUpdateDownloadsAndInstalls(t *testing.T) {
	payload := []byte("payload bytes")
	hash := sha256Hex(payload)
	gh := &fakeGitHub{
		files: map[string][]byte{
			"SenBoost-Setup.exe": payload,
			"SHA256SUMS.txt":     checksumFile(hash, "SenBoost-Setup.exe"),
		},
	}
	gh.serve = func(base string) (int, []apiRelease) {
		return http.StatusOK, []apiRelease{release("v1.1.0",
			installAsset(base, "SenBoost-Setup.exe", int64(len(payload))),
			installAsset(base, "SHA256SUMS.txt", 100),
		)}
	}
	env := newEnv(t, "windows", "1.0.0", gh)
	if snap := env.u.Check(context.Background()); snap.Status != contract.UpdateAvailable {
		t.Fatalf("check = %+v", snap)
	}
	if err := env.u.StartUpdate(context.Background()); err != nil {
		t.Fatalf("StartUpdate: %v", err)
	}
	if snap := env.u.State(); snap.Status != contract.UpdateDownloading {
		t.Fatalf("state right after StartUpdate = %+v", snap)
	}
	waitForState(t, env.u, contract.UpdateInstalling)
	waitLaunch := time.Now().Add(2 * time.Second)
	for len(env.launches.list()) == 0 && time.Now().Before(waitLaunch) {
		time.Sleep(10 * time.Millisecond)
	}
	if got := env.launches.list(); len(got) != 1 {
		t.Fatalf("launches = %v, want one", got)
	}
	var sawReady bool
	for _, ev := range env.events.list() {
		if ev.Status == contract.UpdateReady {
			sawReady = true
		}
	}
	if !sawReady {
		t.Errorf("no ready event emitted")
	}
}

func TestStartUpdateLaunchFailure(t *testing.T) {
	payload := []byte("payload")
	hash := sha256Hex(payload)
	gh := &fakeGitHub{
		files: map[string][]byte{
			"SenBoost-Setup.exe": payload,
			"SHA256SUMS.txt":     checksumFile(hash, "SenBoost-Setup.exe"),
		},
	}
	gh.serve = func(base string) (int, []apiRelease) {
		return http.StatusOK, []apiRelease{release("v1.1.0",
			installAsset(base, "SenBoost-Setup.exe", int64(len(payload))),
			installAsset(base, "SHA256SUMS.txt", 100),
		)}
	}
	env := newEnv(t, "windows", "1.0.0", gh)
	env.launches.err = errors.New("no exec")
	env.u.Check(context.Background())
	err := env.u.Update(context.Background())
	var pe *contract.Error
	if !errors.As(err, &pe) || pe.Code != contract.CodeUpdateLaunch {
		t.Fatalf("error = %v, want code %s", err, contract.CodeUpdateLaunch)
	}
	if snap := env.u.State(); snap.Status != contract.UpdateError || snap.Code != contract.CodeUpdateLaunch {
		t.Fatalf("state = %+v", snap)
	}
}

func TestConcurrentCheckAndDownloadDoNotRace(t *testing.T) {
	payload := []byte("slow payload")
	hash := sha256Hex(payload)
	gate := make(chan struct{})
	gateAPI := make(chan struct{})
	gh := &fakeGitHub{
		files: map[string][]byte{
			"SenBoost-Setup.exe": payload,
			"SHA256SUMS.txt":     checksumFile(hash, "SenBoost-Setup.exe"),
		},
		gateFile: "SenBoost-Setup.exe",
		gate:     gate,
		gateAPI:  gateAPI,
	}
	gh.serve = func(base string) (int, []apiRelease) {
		return http.StatusOK, []apiRelease{release("v1.1.0",
			installAsset(base, "SenBoost-Setup.exe", int64(len(payload))),
			installAsset(base, "SHA256SUMS.txt", 100),
		)}
	}
	env := newEnv(t, "windows", "1.0.0", gh)

	checkDone := make(chan contract.UpdateState, 1)
	go func() {
		checkDone <- env.u.Check(context.Background())
	}()
	waitForState(t, env.u, contract.UpdateChecking)
	if again := env.u.CheckAsync(context.Background()); again.Status != contract.UpdateChecking {
		t.Fatalf("busy check returned %+v", again)
	}
	close(gateAPI)
	first := <-checkDone
	if first.Status != contract.UpdateAvailable || !first.CanInstall {
		t.Fatalf("check = %+v", first)
	}
	env.gh.mu.Lock()
	apiCount := env.gh.apiCount
	env.gh.mu.Unlock()
	if apiCount != 1 {
		t.Errorf("api requests = %d, want 1", apiCount)
	}

	downloadDone := make(chan error, 1)
	go func() {
		downloadDone <- env.u.Download(context.Background())
	}()
	waitForState(t, env.u, contract.UpdateDownloading)

	if snap := env.u.CheckAsync(context.Background()); snap.Status != contract.UpdateDownloading {
		t.Errorf("Check during download changed state: %+v", snap)
	}
	var pe *contract.Error
	if err := env.u.Download(context.Background()); !errors.As(err, &pe) || pe.Code != contract.CodeUpdateBusy {
		t.Errorf("second Download = %v, want UPDATE_BUSY", err)
	}
	if err := env.u.StartUpdate(context.Background()); !errors.As(err, &pe) || pe.Code != contract.CodeUpdateBusy {
		t.Errorf("StartUpdate during download = %v, want UPDATE_BUSY", err)
	}
	if err := env.u.Install(); !errors.As(err, &pe) || pe.Code != contract.CodeUpdateBusy {
		t.Errorf("Install during download = %v, want UPDATE_BUSY", err)
	}

	close(gate)
	if err := <-downloadDone; err != nil {
		t.Fatalf("Download: %v", err)
	}
	if snap := env.u.State(); snap.Status != contract.UpdateReady {
		t.Fatalf("final state = %+v", snap)
	}
}

func TestValidateGitHubURL(t *testing.T) {
	allowed := []string{
		"https://github.com/maeneko/senboost/releases/download/v1.1.0/SenBoost-Setup.exe",
		"https://objects.githubusercontent.com/github-production-release-asset/123",
		"https://release-assets.githubusercontent.com/some/asset?sig=abc",
		"https://GITHUB.COM/maeneko/senboost",
	}
	for _, raw := range allowed {
		u, err := url.Parse(raw)
		if err != nil {
			t.Fatal(err)
		}
		if err := validateGitHubURL(u); err != nil {
			t.Errorf("validateGitHubURL(%q) = %v, want nil", raw, err)
		}
	}
	blocked := []string{
		"http://github.com/maeneko/senboost/releases/download/v1.1.0/SenBoost-Setup.exe",
		"https://evil.example/SenBoost-Setup.exe",
		"https://github.com.evil.example/SenBoost-Setup.exe",
		"https://raw.githubusercontent.com/maeneko/senboost/main/README.md",
		"file:///tmp/SenBoost-Setup.exe",
		"ftp://github.com/x",
	}
	for _, raw := range blocked {
		u, err := url.Parse(raw)
		if err != nil {
			t.Fatal(err)
		}
		if err := validateGitHubURL(u); err == nil {
			t.Errorf("validateGitHubURL(%q) = nil, want error", raw)
		}
	}
	if err := validateGitHubURL(nil); err == nil {
		t.Errorf("validateGitHubURL(nil) = nil, want error")
	}
}

func TestRedirectToDisallowedHostIsRejected(t *testing.T) {
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("payload"))
	}))
	defer target.Close()
	redirector := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, target.URL, http.StatusFound)
	}))
	defer redirector.Close()

	// The default validator only allows https on GitHub hosts, so the http
	// redirect target must be refused before the body is read.
	u := New(Config{
		CurrentVersion: "1.0.0",
		Platform:       "windows",
		Client:         redirector.Client(),
		TempDir:        t.TempDir(),
	})
	req, err := http.NewRequest(http.MethodGet, redirector.URL, nil)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := u.requestClient().Do(req)
	if err == nil {
		resp.Body.Close()
		t.Fatal("redirect to http host was followed, want error")
	}
}

func TestDefaultValidateURLRejectsAssetOnDownload(t *testing.T) {
	payload := []byte("payload")
	hash := sha256Hex(payload)
	gh := &fakeGitHub{
		files: map[string][]byte{
			"SenBoost-Setup.exe": payload,
			"SHA256SUMS.txt":     checksumFile(hash, "SenBoost-Setup.exe"),
		},
	}
	gh.serve = func(base string) (int, []apiRelease) {
		return http.StatusOK, []apiRelease{release("v1.1.0",
			installAsset(base, "SenBoost-Setup.exe", int64(len(payload))),
			installAsset(base, "SHA256SUMS.txt", 100),
		)}
	}
	srv := gh.Start(t)
	u := New(Config{
		CurrentVersion: "1.0.0",
		Platform:       "windows",
		APIBaseURL:     srv.URL,
		Client:         srv.Client(),
		TempDir:        t.TempDir(),
		Now:            func() time.Time { return fixedNow },
	})
	// The checksum URL is http on loopback, so a check cannot produce an
	// installable release with the production allowlist.
	snap := u.Check(context.Background())
	if snap.Status != contract.UpdateAvailable || snap.CanInstall || snap.Code != contract.CodeUpdateNoChecksum {
		t.Fatalf("snap = %+v", snap)
	}
}
