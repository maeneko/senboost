package services

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/maeneko/senboost/internal/app/elevate"
	"github.com/maeneko/senboost/internal/app/helperclient"
	"github.com/maeneko/senboost/internal/contract"
)

// SetupService drives the first-run installer.
type SetupService struct {
	deps Deps
}

// NewSetupService creates the setup service.
func NewSetupService(deps Deps) *SetupService { return &SetupService{deps: deps} }

// SetupModeInfo describes the current installer context.
type SetupModeInfo struct {
	Mode          string `json:"mode"`
	Platform      string `json:"platform"`
	Target        string `json:"target"`
	HelperPath    string `json:"helperPath"`
	TrayAvailable bool   `json:"trayAvailable"`
}

// Mode reports whether this window is the standalone setup screen.
func (s *SetupService) Mode() SetupModeInfo {
	mode := "home"
	if s.deps.SetupMode {
		mode = "setup"
	}
	return SetupModeInfo{
		Mode:          mode,
		Platform:      runtime.GOOS,
		Target:        installTarget(),
		HelperPath:    helperclient.FindHelperBinary(),
		TrayAvailable: s.deps.TrayAvailable,
	}
}

// Install runs `senboost-helper setup` elevated, tails its progress file and
// re-emits every line as setup:progress. It returns the final progress line.
func (s *SetupService) Install() (contract.SetupProgress, error) {
	target := installTarget()
	helperPath := helperclient.FindHelperBinary()
	if helperPath == "" {
		err := errors.New("senboost-helper не найден рядом с приложением")
		s.deps.Bus.EmitSetup(contract.SetupProgress{Step: "error", Percent: 0, Done: true, Error: err.Error()})
		return contract.SetupProgress{Step: "error", Percent: 0, Done: true, Error: err.Error()}, err
	}

	progressFile, err := os.CreateTemp("", "senboost-setup-*.jsonl")
	if err != nil {
		return contract.SetupProgress{}, err
	}
	progressPath := progressFile.Name()
	_ = progressFile.Close()
	defer os.Remove(progressPath)

	args := []string{"setup", "--target", target, "--progress", progressPath}
	if assets := assetsDir(); assets != "" {
		args = append(args, "--assets", assets)
	}

	s.deps.Bus.EmitSetup(contract.SetupProgress{
		Step:    "elevate",
		Percent: 1,
		Message: "запрос прав администратора",
	})

	runDone := make(chan error, 1)
	go func() {
		if os.Getenv("SENBOOST_SETUP_NO_ELEVATE") == "1" {
			cmd := exec.Command(helperPath, args...)
			output, runErr := cmd.CombinedOutput()
			if runErr != nil {
				runDone <- fmt.Errorf("%w: %s", runErr, strings.TrimSpace(string(output)))
				return
			}
			runDone <- nil
			return
		}
		runDone <- elevate.Run(helperPath, args)
	}()

	return s.tailProgress(progressPath, runDone)
}

func (s *SetupService) tailProgress(path string, runDone <-chan error) (contract.SetupProgress, error) {
	file, err := os.Open(path)
	if err != nil {
		return contract.SetupProgress{}, err
	}
	defer file.Close()
	reader := bufio.NewReader(file)

	deadline := time.Now().Add(10 * time.Minute)
	var last contract.SetupProgress
	var runErr error
	runFinished := false

	for {
		line, readErr := reader.ReadBytes('\n')
		if len(strings.TrimSpace(string(line))) > 0 {
			var progress contract.SetupProgress
			if json.Unmarshal(line, &progress) == nil {
				last = progress
				s.deps.Bus.EmitSetup(progress)
				if progress.Done {
					if progress.Error != "" {
						return progress, errors.New(progress.Error)
					}
					return progress, nil
				}
			}
		}
		if readErr != nil && !errors.Is(readErr, io.EOF) {
			return last, readErr
		}

		if !runFinished {
			select {
			case runErr = <-runDone:
				runFinished = true
			default:
			}
		}

		if readErr != nil { // EOF: poll for appended lines.
			if runFinished && runErr != nil {
				s.deps.Bus.EmitSetup(contract.SetupProgress{Step: "error", Percent: last.Percent, Done: true, Error: runErr.Error()})
				return last, runErr
			}
			// On macOS/Linux the elevated command exits only after setup is
			// done, so a clean exit without a done line is a failure. On
			// Windows ShellExecute returns immediately, so keep waiting.
			if runFinished && runErr == nil && runtime.GOOS != "windows" {
				err := errors.New("установщик завершился без отчёта о прогрессе")
				s.deps.Bus.EmitSetup(contract.SetupProgress{Step: "error", Percent: last.Percent, Done: true, Error: err.Error()})
				return last, err
			}
			if time.Now().After(deadline) {
				err := errors.New("истекло время ожидания установки")
				s.deps.Bus.EmitSetup(contract.SetupProgress{Step: "error", Percent: last.Percent, Done: true, Error: err.Error()})
				return last, err
			}
			time.Sleep(150 * time.Millisecond)
			continue
		}
	}
}

func installTarget() string {
	if target := os.Getenv("SENBOOST_INSTALL_TARGET"); target != "" {
		return target
	}
	switch runtime.GOOS {
	case "darwin":
		return "/Library/Application Support/SenBoost"
	case "windows":
		if programData := os.Getenv("ProgramData"); programData != "" {
			return filepath.Join(programData, "SenBoost")
		}
		return `C:\ProgramData\SenBoost`
	default:
		return "/opt/senboost"
	}
}

// assetsDir locates the optional payload directory next to the GUI binary.
func assetsDir() string {
	exe, err := os.Executable()
	if err != nil {
		return ""
	}
	dir := filepath.Dir(exe)
	for _, candidate := range []string{
		filepath.Join(dir, "assets"),
		filepath.Join(dir, "..", "Resources", "assets"),
	} {
		if info, err := os.Stat(candidate); err == nil && info.IsDir() {
			return candidate
		}
	}
	return ""
}
