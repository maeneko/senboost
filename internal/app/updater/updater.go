// Package updater checks GitHub Releases for a newer SenBoost build, downloads
// the platform installer, verifies its SHA-256 checksum and launches it. It
// depends only on the standard library and contract; the Wails event emitter
// and the installer launcher are injected so the whole flow is testable.
package updater

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/maeneko/senboost/internal/contract"
	"github.com/maeneko/senboost/internal/logging"
)

const (
	defaultAPIBase   = "https://api.github.com"
	defaultRepo      = "maeneko/senboost"
	checksumAsset    = "SHA256SUMS.txt"
	maxReleaseNotes  = 2000
	checkTimeout     = 10 * time.Second
	releasesLimit    = 30
	checksumMaxBytes = 1 << 20
	releasesMaxBytes = 4 << 20
	progressGap      = 100 * time.Millisecond
	tempSubdir       = "senboost-update"
)

// Human phrases that reach the settings card. Each stays within one line of
// the card's hint at the default window width; technical detail goes to the log.
const (
	msgNetwork     = "Нет связи. Проверьте интернет."
	msgAPI         = "Сервер обновлений недоступен"
	msgDownload    = "Не удалось скачать обновление"
	msgDownloadNet = "Нет связи. Проверьте интернет."
	msgChecksum    = "Файл обновления повреждён"
	msgNoAsset     = "Сборки для этой системы нет."
	msgUnsupported = "Для этой системы обновления не выпускаются."
	msgNoChecksum  = "В выпуске нет контрольных сумм — обновление не устанавливается."
	msgLaunch      = "Не удалось запустить установщик"
	msgBusy        = "Обновление уже выполняется."
	msgUnavailable = "Обновление недоступно."
	msgNotReady    = "Обновление не готово к установке."
)

// Config configures an Updater. Zero values select production defaults; tests
// override the HTTP seam, the URL allowlist and the launcher.
type Config struct {
	CurrentVersion string
	Platform       string
	Repo           string
	APIBaseURL     string
	Client         *http.Client
	TempDir        string
	Emit           func(contract.UpdateState)
	Now            func() time.Time
	// ValidateURL guards the installer and checksum URLs, including redirect
	// targets. Nil uses the GitHub-only https allowlist.
	ValidateURL func(*url.URL) error
	// Launch starts the verified installer. Nil uses the platform launcher.
	Launch func(path string) error
	// Logger receives the update check, download progress, checksum result
	// and launch diagnostics. Nil discards them.
	Logger *slog.Logger
}

// releaseInfo is the selected newer release kept between Check and Download.
type releaseInfo struct {
	Latest      string
	ReleaseURL  string
	PublishedAt string
	Notes       string
	AssetName   string
	AssetURL    string
	AssetSize   int64
	ChecksumURL string
	Checksum    string
	CanInstall  bool
	Code        contract.Code
	Message     string
}

// Updater owns the update state machine. One mutex guards all state; callers
// read snapshots.
type Updater struct {
	cfg Config
	log *slog.Logger

	mu           sync.Mutex
	state        contract.UpdateState
	release      *releaseInfo
	checksumURL  string
	checksumHash string
	downloadPath string
}

// New creates an updater with production defaults for unset fields.
func New(cfg Config) *Updater {
	if cfg.Platform == "" {
		cfg.Platform = runtime.GOOS
	}
	if cfg.Repo == "" {
		cfg.Repo = defaultRepo
	}
	if cfg.APIBaseURL == "" {
		cfg.APIBaseURL = defaultAPIBase
	}
	if cfg.Client == nil {
		cfg.Client = &http.Client{}
	}
	if cfg.TempDir == "" {
		cfg.TempDir = os.TempDir()
	}
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	if cfg.ValidateURL == nil {
		cfg.ValidateURL = validateGitHubURL
	}
	if cfg.Launch == nil {
		cfg.Launch = launchInstaller
	}
	u := &Updater{cfg: cfg, log: logging.OrDiscard(cfg.Logger)}
	u.state = contract.UpdateState{
		Status:  contract.UpdateIdle,
		Current: cfg.CurrentVersion,
	}
	return u
}

// State returns the current snapshot.
func (u *Updater) State() contract.UpdateState {
	u.mu.Lock()
	defer u.mu.Unlock()
	return u.state
}

// updateState applies fn under the lock, then emits the resulting snapshot.
func (u *Updater) updateState(fn func(*contract.UpdateState)) contract.UpdateState {
	u.mu.Lock()
	fn(&u.state)
	snap := u.state
	emit := u.cfg.Emit
	u.mu.Unlock()
	if emit != nil {
		emit(snap)
	}
	return snap
}

func (u *Updater) fail(code contract.Code, message string) contract.UpdateState {
	return u.updateState(func(s *contract.UpdateState) {
		s.Status = contract.UpdateError
		s.Code = code
		s.Message = message
		s.CanInstall = false
		s.Percent = 0
	})
}

// Check runs a blocking update check and returns the resulting snapshot.
func (u *Updater) Check(ctx context.Context) contract.UpdateState {
	if !u.beginCheck() {
		return u.State()
	}
	return u.runCheck(ctx)
}

// CheckAsync starts a check in the background and returns the snapshot right
// away; the result arrives through the emitted update:state events.
func (u *Updater) CheckAsync(ctx context.Context) contract.UpdateState {
	if !u.beginCheck() {
		return u.State()
	}
	snap := u.State()
	logging.Go(u.log, "updater.check", func() {
		u.runCheck(ctx)
	})
	return snap
}

// beginCheck flips the state to checking. It reports false while a check,
// download or installation is already in flight.
func (u *Updater) beginCheck() bool {
	u.mu.Lock()
	switch u.state.Status {
	case contract.UpdateChecking, contract.UpdateDownloading, contract.UpdateInstalling:
		u.mu.Unlock()
		return false
	}
	u.release = nil
	u.checksumURL = ""
	u.checksumHash = ""
	u.downloadPath = ""
	u.state = contract.UpdateState{
		Status:    contract.UpdateChecking,
		Current:   u.cfg.CurrentVersion,
		CheckedAt: u.state.CheckedAt,
	}
	snap := u.state
	emit := u.cfg.Emit
	u.mu.Unlock()
	if emit != nil {
		emit(snap)
	}
	return true
}

type apiRelease struct {
	TagName     string     `json:"tag_name"`
	Name        string     `json:"name"`
	Body        string     `json:"body"`
	HTMLURL     string     `json:"html_url"`
	PublishedAt string     `json:"published_at"`
	Draft       bool       `json:"draft"`
	Prerelease  bool       `json:"prerelease"`
	Assets      []apiAsset `json:"assets"`
}

type apiAsset struct {
	Name               string `json:"name"`
	BrowserDownloadURL string `json:"browser_download_url"`
	Size               int64  `json:"size"`
}

func (u *Updater) fetchReleases(ctx context.Context) ([]apiRelease, contract.Code, error) {
	endpoint := strings.TrimRight(u.cfg.APIBaseURL, "/") + "/repos/" + u.cfg.Repo + "/releases?per_page=" + fmt.Sprint(releasesLimit)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		u.log.Error("update check: build releases request failed", "error", err)
		return nil, contract.CodeUpdateAPI, err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("X-GitHub-Api-Version", "2022-11-28")
	req.Header.Set("User-Agent", "SenBoost/"+u.cfg.CurrentVersion)

	resp, err := u.cfg.Client.Do(req)
	if err != nil {
		u.log.Error("update check: releases request failed", "endpoint", endpoint, "error", err)
		return nil, contract.CodeUpdateNetwork, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		u.log.Error("update check: releases request returned unexpected status", "status", resp.StatusCode)
		return nil, contract.CodeUpdateAPI, fmt.Errorf("releases status %d", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, releasesMaxBytes))
	if err != nil {
		u.log.Error("update check: read releases body failed", "error", err)
		return nil, contract.CodeUpdateNetwork, err
	}
	var releases []apiRelease
	if err := json.Unmarshal(body, &releases); err != nil {
		u.log.Error("update check: decode releases failed", "error", err)
		return nil, contract.CodeUpdateAPI, err
	}
	u.log.Debug("update check: releases fetched", "count", len(releases))
	return releases, "", nil
}

func (u *Updater) runCheck(ctx context.Context) contract.UpdateState {
	cctx, cancel := context.WithTimeout(ctx, checkTimeout)
	defer cancel()
	u.log.Info("update check started", "current", u.cfg.CurrentVersion, "platform", u.cfg.Platform)

	releases, code, err := u.fetchReleases(cctx)
	if err != nil {
		u.log.Error("update check failed", "code", string(code), "error", err)
		if code == contract.CodeUpdateAPI {
			return u.fail(code, msgAPI)
		}
		return u.fail(contract.CodeUpdateNetwork, msgNetwork)
	}

	current, err := ParseSemver(u.cfg.CurrentVersion)
	if err != nil {
		u.log.Warn("update check: cannot parse current version", "current", u.cfg.CurrentVersion, "error", err)
		current = Semver{}
	}

	var best *apiRelease
	var bestVer Semver
	for i := range releases {
		r := &releases[i]
		if r.Draft || r.Prerelease {
			continue
		}
		v, err := ParseSemver(r.TagName)
		if err != nil {
			continue
		}
		if CompareSemver(v, current) <= 0 {
			continue
		}
		if best == nil || CompareSemver(v, bestVer) > 0 {
			best = r
			bestVer = v
		}
	}

	now := u.cfg.Now().UTC().Format(time.RFC3339)
	if best == nil {
		u.log.Info("update check finished: up to date", "current", u.cfg.CurrentVersion)
		return u.updateState(func(s *contract.UpdateState) {
			*s = contract.UpdateState{
				Status:    contract.UpdateUpToDate,
				Current:   u.cfg.CurrentVersion,
				CheckedAt: now,
			}
		})
	}

	info := releaseInfo{
		Latest:      bestVer.String(),
		ReleaseURL:  best.HTMLURL,
		PublishedAt: best.PublishedAt,
		Notes:       capNotes(best.Body),
	}
	installer := installerAssetName(u.cfg.Platform)
	var installerAsset, checksumAssetInfo *apiAsset
	for i := range best.Assets {
		a := &best.Assets[i]
		if strings.EqualFold(a.Name, checksumAsset) {
			checksumAssetInfo = a
		}
		if installer != "" && strings.EqualFold(a.Name, installer) {
			installerAsset = a
		}
	}

	switch {
	case installer == "":
		u.log.Warn("update check: no installer asset for this platform", "current", u.cfg.CurrentVersion, "latest", info.Latest, "platform", u.cfg.Platform)
		info.Code = contract.CodeUpdateUnsupported
		info.Message = msgUnsupported
	case installerAsset == nil:
		u.log.Warn("update check: release has no installer asset", "latest", info.Latest, "expectedAsset", installer)
		info.Code = contract.CodeUpdateNoAsset
		info.Message = msgNoAsset
	case checksumAssetInfo == nil:
		u.log.Warn("update check: release has no checksum file", "latest", info.Latest, "expectedAsset", checksumAsset)
		info.Code = contract.CodeUpdateNoChecksum
		info.Message = msgNoChecksum
	default:
		sum, err := u.fetchChecksum(cctx, checksumAssetInfo.BrowserDownloadURL, installer)
		if err != nil {
			u.log.Error("update check: fetch checksum failed", "url", checksumAssetInfo.BrowserDownloadURL, "error", err)
			info.Code = contract.CodeUpdateNoChecksum
			info.Message = msgNoChecksum
			break
		}
		info.AssetName = installerAsset.Name
		info.AssetURL = installerAsset.BrowserDownloadURL
		info.AssetSize = installerAsset.Size
		info.ChecksumURL = checksumAssetInfo.BrowserDownloadURL
		info.Checksum = sum
		info.CanInstall = true
	}

	u.log.Info("update check finished",
		"current", u.cfg.CurrentVersion, "latest", info.Latest,
		"asset", info.AssetName, "assetSize", info.AssetSize, "canInstall", info.CanInstall,
		"code", string(info.Code), "message", info.Message)

	u.mu.Lock()
	u.release = &info
	u.checksumURL = info.ChecksumURL
	u.checksumHash = info.Checksum
	u.downloadPath = ""
	next := contract.UpdateState{
		Status:      contract.UpdateAvailable,
		Current:     u.cfg.CurrentVersion,
		Latest:      info.Latest,
		ReleaseURL:  info.ReleaseURL,
		PublishedAt: info.PublishedAt,
		Notes:       info.Notes,
		CheckedAt:   now,
		AssetName:   info.AssetName,
		AssetSize:   info.AssetSize,
		CanInstall:  info.CanInstall,
		Code:        info.Code,
		Message:     info.Message,
	}
	u.state = next
	emit := u.cfg.Emit
	u.mu.Unlock()
	if emit != nil {
		emit(next)
	}
	return next
}

func (u *Updater) fetchChecksum(ctx context.Context, rawURL, installer string) (string, error) {
	if err := u.validateURLString(rawURL); err != nil {
		return "", err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("User-Agent", "SenBoost/"+u.cfg.CurrentVersion)
	resp, err := u.requestClient().Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("checksum status %d", resp.StatusCode)
	}
	if resp.Request != nil && resp.Request.URL != nil {
		if err := u.cfg.ValidateURL(resp.Request.URL); err != nil {
			return "", err
		}
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, checksumMaxBytes))
	if err != nil {
		return "", err
	}
	sum := lookupChecksum(parseChecksums(data), installer)
	if sum == "" {
		return "", fmt.Errorf("no checksum entry for %s", installer)
	}
	return sum, nil
}

// installerAssetName maps the running OS to the published installer asset.
// macOS and other platforms have no build yet.
func installerAssetName(platform string) string {
	switch strings.ToLower(platform) {
	case "windows":
		return "SenBoost-Setup.exe"
	case "linux":
		return "SenBoost-Setup.run"
	default:
		return ""
	}
}

func capNotes(body string) string {
	notes := strings.TrimSpace(body)
	if notes == "" {
		return ""
	}
	runes := []rune(notes)
	if len(runes) <= maxReleaseNotes {
		return notes
	}
	return string(runes[:maxReleaseNotes]) + "…"
}

// Download fetches the available installer into the temp directory, reports
// progress and verifies its SHA-256 checksum. A failed or corrupted download
// leaves no file behind.
func (u *Updater) Download(ctx context.Context) error {
	u.mu.Lock()
	switch u.state.Status {
	case contract.UpdateDownloading, contract.UpdateInstalling, contract.UpdateChecking:
		u.mu.Unlock()
		return contract.NewError(contract.CodeUpdateBusy, msgBusy)
	}
	info, snap, ok := u.markDownloadingLocked()
	emit := u.cfg.Emit
	u.mu.Unlock()
	if !ok {
		return contract.NewError(contract.CodeUpdateUnavailable, msgUnavailable)
	}
	if emit != nil {
		emit(snap)
	}
	return u.runDownload(ctx, info)
}

func (u *Updater) markDownloadingLocked() (releaseInfo, contract.UpdateState, bool) {
	if u.state.Status != contract.UpdateAvailable || !u.state.CanInstall || u.release == nil {
		return releaseInfo{}, contract.UpdateState{}, false
	}
	info := *u.release
	u.state.Status = contract.UpdateDownloading
	u.state.Percent = 0
	u.state.Downloaded = 0
	u.state.Code = ""
	u.state.Message = ""
	return info, u.state, true
}

func (u *Updater) runDownload(ctx context.Context, info releaseInfo) error {
	u.log.Info("update download started", "asset", info.AssetName, "size", info.AssetSize, "latest", info.Latest)
	if err := u.validateURLString(info.AssetURL); err != nil {
		u.log.Error("update download: reject asset url", "error", err)
		u.fail(contract.CodeUpdateDownload, msgDownload)
		return contract.NewError(contract.CodeUpdateDownload, msgDownload)
	}
	if info.Checksum == "" {
		u.log.Error("update download: missing checksum")
		u.fail(contract.CodeUpdateNoChecksum, msgNoChecksum)
		return contract.NewError(contract.CodeUpdateNoChecksum, msgNoChecksum)
	}

	dir := filepath.Join(u.cfg.TempDir, tempSubdir)
	_ = os.RemoveAll(dir)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		u.log.Error("update download: create temp dir failed", "dir", dir, "error", err)
		u.fail(contract.CodeUpdateDownload, msgDownload)
		return contract.NewError(contract.CodeUpdateDownload, msgDownload)
	}
	mode := os.FileMode(0o644)
	assetBase := baseName(info.AssetName)
	if strings.HasSuffix(strings.ToLower(assetBase), ".run") {
		mode = 0o755
	}
	path := filepath.Join(dir, assetBase)

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, info.AssetURL, nil)
	if err != nil {
		u.log.Error("update download: build request failed", "error", err)
		u.fail(contract.CodeUpdateDownload, msgDownload)
		return contract.NewError(contract.CodeUpdateDownload, msgDownload)
	}
	req.Header.Set("User-Agent", "SenBoost/"+u.cfg.CurrentVersion)
	resp, err := u.requestClient().Do(req)
	if err != nil {
		u.log.Error("update download: request failed", "error", err)
		u.fail(contract.CodeUpdateNetwork, msgDownloadNet)
		return contract.NewError(contract.CodeUpdateNetwork, msgDownloadNet)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		u.log.Error("update download: unexpected status", "status", resp.StatusCode)
		u.fail(contract.CodeUpdateDownload, msgDownload)
		return contract.NewError(contract.CodeUpdateDownload, msgDownload)
	}
	if resp.Request != nil && resp.Request.URL != nil {
		if err := u.cfg.ValidateURL(resp.Request.URL); err != nil {
			u.log.Error("update download: redirect url rejected", "error", err)
			u.fail(contract.CodeUpdateDownload, msgDownload)
			return contract.NewError(contract.CodeUpdateDownload, msgDownload)
		}
	}

	file, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, mode)
	if err != nil {
		u.log.Error("update download: create file failed", "path", path, "error", err)
		u.fail(contract.CodeUpdateDownload, msgDownload)
		return contract.NewError(contract.CodeUpdateDownload, msgDownload)
	}
	_ = file.Chmod(mode)

	total := info.AssetSize
	if total <= 0 && resp.ContentLength > 0 {
		total = resp.ContentLength
	}
	hasher := sha256.New()
	writer := &progressWriter{u: u, total: total, logNext: 10}
	if _, err := io.Copy(io.MultiWriter(file, hasher, writer), resp.Body); err != nil {
		_ = file.Close()
		_ = os.Remove(path)
		u.log.Error("update download: body read failed", "error", err)
		u.fail(contract.CodeUpdateDownload, msgDownload)
		return contract.NewError(contract.CodeUpdateDownload, msgDownload)
	}
	closeErr := file.Close()
	if closeErr != nil {
		_ = os.Remove(path)
		u.log.Error("update download: close file failed", "path", path, "error", closeErr)
		u.fail(contract.CodeUpdateDownload, msgDownload)
		return contract.NewError(contract.CodeUpdateDownload, msgDownload)
	}

	got := hex.EncodeToString(hasher.Sum(nil))
	if !strings.EqualFold(got, info.Checksum) {
		_ = os.Remove(path)
		u.log.Error("update download: checksum mismatch", "got", got, "want", info.Checksum, "asset", info.AssetName)
		u.fail(contract.CodeUpdateChecksum, msgChecksum)
		return contract.NewError(contract.CodeUpdateChecksum, msgChecksum)
	}
	u.log.Info("update download: checksum verified", "asset", info.AssetName, "sha256", got, "bytes", writer.written, "path", path)

	u.updateState(func(s *contract.UpdateState) {
		u.downloadPath = path
		s.Status = contract.UpdateReady
		s.Downloaded = writer.written
		if total > 0 {
			s.AssetSize = total
		}
		s.Percent = 100
		s.CanInstall = true
		s.Code = ""
		s.Message = ""
	})
	return nil
}

// progressWriter counts downloaded bytes and emits throttled progress events.
type progressWriter struct {
	u        *Updater
	total    int64
	written  int64
	lastPct  int
	lastTime time.Time
	// logNext is the next 10% milestone written to the persistent log.
	logNext int
}

func (w *progressWriter) Write(p []byte) (int, error) {
	w.written += int64(len(p))
	// The bar stops at 99% until the checksum passes and the state becomes
	// ready; 100% belongs to the verified file.
	percent := 0
	if w.total > 0 {
		percent = int(w.written * 100 / w.total)
		if percent > 99 {
			percent = 99
		}
	}
	if percent > 0 && percent >= w.logNext {
		w.u.log.Info("update download progress", "percent", percent, "downloaded", w.written, "total", w.total)
		w.logNext = (percent/10 + 1) * 10
	}
	now := w.u.cfg.Now()
	if percent == w.lastPct && !w.lastTime.IsZero() {
		return len(p), nil
	}
	if !w.lastTime.IsZero() && now.Sub(w.lastTime) < progressGap && percent < 100 {
		return len(p), nil
	}
	w.lastPct = percent
	w.lastTime = now
	w.u.setProgress(w.written, percent)
	return len(p), nil
}

func (u *Updater) setProgress(downloaded int64, percent int) {
	u.mu.Lock()
	if u.state.Status != contract.UpdateDownloading {
		u.mu.Unlock()
		return
	}
	if percent < u.state.Percent {
		percent = u.state.Percent
	}
	u.state.Downloaded = downloaded
	u.state.Percent = percent
	snap := u.state
	emit := u.cfg.Emit
	u.mu.Unlock()
	if emit != nil {
		emit(snap)
	}
}

// Install launches the downloaded and verified installer. The app stays open:
// the installer hands the maintenance screen over to this window.
func (u *Updater) Install() error {
	u.mu.Lock()
	if u.state.Status != contract.UpdateReady || u.downloadPath == "" {
		status := u.state.Status
		u.mu.Unlock()
		switch status {
		case contract.UpdateDownloading, contract.UpdateChecking, contract.UpdateInstalling:
			return contract.NewError(contract.CodeUpdateBusy, msgBusy)
		default:
			return contract.NewError(contract.CodeUpdateUnavailable, msgNotReady)
		}
	}
	path := u.downloadPath
	u.state.Status = contract.UpdateInstalling
	u.state.Code = ""
	u.state.Message = ""
	snap := u.state
	emit := u.cfg.Emit
	u.mu.Unlock()
	if emit != nil {
		emit(snap)
	}
	u.log.Info("update install: launching installer", "path", path)
	if err := u.cfg.Launch(path); err != nil {
		u.log.Error("update install: launch installer failed", "path", path, "error", err)
		u.fail(contract.CodeUpdateLaunch, msgLaunch)
		return contract.NewError(contract.CodeUpdateLaunch, msgLaunch)
	}
	u.log.Info("update install: installer launched", "path", path)
	return nil
}

// Update downloads (when needed), verifies and installs the update, blocking
// until the installer is launched.
func (u *Updater) Update(ctx context.Context) error {
	u.mu.Lock()
	status := u.state.Status
	u.mu.Unlock()
	switch status {
	case contract.UpdateReady:
		return u.Install()
	case contract.UpdateAvailable:
		if err := u.Download(ctx); err != nil {
			return err
		}
		return u.Install()
	case contract.UpdateDownloading, contract.UpdateChecking, contract.UpdateInstalling:
		return contract.NewError(contract.CodeUpdateBusy, msgBusy)
	default:
		return contract.NewError(contract.CodeUpdateUnavailable, msgUnavailable)
	}
}

// StartUpdate is the non-blocking form used by UpdateService.Update: it
// reserves the state and runs download, verification and launch in the
// background, reporting every transition through events.
func (u *Updater) StartUpdate(ctx context.Context) error {
	u.mu.Lock()
	switch u.state.Status {
	case contract.UpdateReady:
		path := u.downloadPath
		u.mu.Unlock()
		if path == "" {
			return contract.NewError(contract.CodeUpdateUnavailable, msgNotReady)
		}
		logging.Go(u.log, "updater.install", func() {
			if err := u.Install(); err != nil {
				u.log.Error("update install failed", "error", err)
			}
		})
		return nil
	case contract.UpdateAvailable:
		if !u.state.CanInstall {
			code := u.state.Code
			if code == "" {
				code = contract.CodeUpdateNoAsset
			}
			u.mu.Unlock()
			return contract.NewError(code, msgUnavailable)
		}
		info, snap, ok := u.markDownloadingLocked()
		emit := u.cfg.Emit
		u.mu.Unlock()
		if !ok {
			return contract.NewError(contract.CodeUpdateUnavailable, msgUnavailable)
		}
		if emit != nil {
			emit(snap)
		}
		logging.Go(u.log, "updater.download", func() {
			if err := u.runDownload(ctx, info); err != nil {
				return
			}
			if err := u.Install(); err != nil {
				u.log.Error("update install failed", "error", err)
			}
		})
		return nil
	case contract.UpdateDownloading, contract.UpdateChecking, contract.UpdateInstalling:
		u.mu.Unlock()
		return contract.NewError(contract.CodeUpdateBusy, msgBusy)
	default:
		u.mu.Unlock()
		return contract.NewError(contract.CodeUpdateUnavailable, msgUnavailable)
	}
}

// requestClient clones the configured client with a redirect guard that
// validates every hop against the URL allowlist.
func (u *Updater) requestClient() *http.Client {
	base := u.cfg.Client
	if base == nil {
		base = http.DefaultClient
	}
	clone := *base
	prev := base.CheckRedirect
	validate := u.cfg.ValidateURL
	clone.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		if len(via) >= 10 {
			return errors.New("too many redirects")
		}
		if err := validate(req.URL); err != nil {
			return err
		}
		if prev != nil {
			return prev(req, via)
		}
		return nil
	}
	return &clone
}

func (u *Updater) validateURLString(raw string) error {
	parsed, err := url.Parse(raw)
	if err != nil {
		return err
	}
	return u.cfg.ValidateURL(parsed)
}

// validateGitHubURL is the production allowlist for downloaded files: https
// only, on GitHub release hosts.
func validateGitHubURL(u *url.URL) error {
	if u == nil {
		return errors.New("empty url")
	}
	if u.Scheme != "https" {
		return fmt.Errorf("unsupported scheme %q", u.Scheme)
	}
	switch strings.ToLower(u.Hostname()) {
	case "github.com", "objects.githubusercontent.com", "release-assets.githubusercontent.com":
		return nil
	}
	return fmt.Errorf("unexpected host %q", u.Hostname())
}
