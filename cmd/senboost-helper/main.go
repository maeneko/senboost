// Command senboost-helper is the privileged side of SenBoost.
//
//	senboost-helper serve [--engine=auto|fake] [--socket PATH]
//	senboost-helper service [--engine=auto|fake] [--socket PATH]
//	senboost-helper setup [--target DIR] [--source FILE] [--app FILE] [--assets DIR] [--shortcuts] [--desktop-shortcut] [--progress FILE] [--serve]
//	senboost-helper remove [--target DIR] [--progress FILE]
//	senboost-helper service-install [--target DIR] [--progress FILE]
//	senboost-helper service-remove [--target DIR] [--progress FILE]
//	senboost-helper service-enable [--target DIR] [--progress FILE]
//	senboost-helper service-disable [--target DIR] [--progress FILE]
//	senboost-helper version
//	senboost-helper --smoke [--cycle]
package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"syscall"
	"time"

	"github.com/maeneko/senboost/internal/appdir"
	"github.com/maeneko/senboost/internal/contract"
	helper "github.com/maeneko/senboost/internal/helper"
	"github.com/maeneko/senboost/internal/helper/config"
	"github.com/maeneko/senboost/internal/helper/engine"
	"github.com/maeneko/senboost/internal/helper/lists"
	"github.com/maeneko/senboost/internal/helper/server"
	"github.com/maeneko/senboost/internal/helper/setup"
)

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "senboost-helper:", err)
		os.Exit(1)
	}
}

func run(args []string) error {
	if len(args) == 0 {
		return usageError()
	}

	switch args[0] {
	case "serve":
		return serve(args[1:])
	case "service":
		return runService(args[1:])
	case "setup":
		return install(args[1:])
	case "remove":
		return remove(args[1:])
	case "service-install":
		return serviceInstall(args[1:])
	case "service-remove":
		return serviceRemove(args[1:])
	case "service-enable":
		return serviceEnable(args[1:])
	case "service-disable":
		return serviceDisable(args[1:])
	case "version", "--version":
		fmt.Println(contract.HelperVersion)
		return nil
	case "smoke":
		return smoke(args[1:])
	case "--smoke":
		return smoke(args[1:])
	case "-h", "--help", "help":
		fmt.Print(usage)
		return nil
	default:
		return usageError()
	}
}

const usage = `senboost-helper commands:
  serve [--engine=auto|fake] [--socket PATH]  run the helper server
  service [--engine=auto|fake] [--socket PATH] run as the Windows SenBoostHelper service
  setup [--target DIR] [--app F] [--progress F] [--serve] install app + helper + service
  remove [--target DIR] [--progress F]        remove the installation
  service-install [--target DIR] [--progress F] register and start only the Windows service
  service-remove [--target DIR] [--progress F]  stop and delete only the Windows service
  service-enable [--target DIR] [--progress F]  turn the Windows service on (auto start at boot)
  service-disable [--target DIR] [--progress F] turn the Windows service off (stop and disable)
  version                                     print the helper version
  --smoke [--cycle]                           connect and send hello (CI smoke)
`

func usageError() error {
	fmt.Fprint(os.Stderr, usage)
	return errors.New("unknown or missing command")
}

// siblingApp finds the GUI binary that ships next to the helper in the
// installer payload, so `senboost-helper setup` installs both by default.
func siblingApp() string {
	name := "senboost"
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	exe, err := os.Executable()
	if err != nil {
		return ""
	}
	candidate := filepath.Join(filepath.Dir(exe), name)
	if info, err := os.Stat(candidate); err == nil && !info.IsDir() {
		return candidate
	}
	return ""
}

// serveOptions are the flags shared by the console server (`serve`) and the
// Windows service (`service`).
type serveOptions struct {
	engineName string
	socket     string
}

func parseServeFlags(name string, args []string) (serveOptions, error) {
	fs := flag.NewFlagSet(name, flag.ContinueOnError)
	engineName := fs.String("engine", "auto", "engine backend: auto (winws2 on Windows, fake elsewhere) or fake")
	socket := fs.String("socket", "", "socket path / named pipe (default: state dir)")
	if err := fs.Parse(args); err != nil {
		return serveOptions{}, err
	}
	return serveOptions{engineName: *engineName, socket: *socket}, nil
}

// helperRuntime is the wired helper: engine, dispatch, config store and the
// listening server. Console and service modes differ only in how it is
// started, logged and stopped.
type helperRuntime struct {
	engine   engine.Engine
	config   *config.Store
	dispatch *helper.Dispatch
	server   *server.Server
	logger   *slog.Logger
	addr     string
}

func newHelperRuntime(opts serveOptions, logger *slog.Logger) (*helperRuntime, error) {
	var eng engine.Engine
	switch opts.engineName {
	case "auto":
		eng = engine.New(engine.Config{AssetsDir: appdir.Zapret2Dir()})
	case "fake":
		eng = engine.NewFake()
	default:
		return nil, fmt.Errorf("unsupported engine %q: use auto or fake", opts.engineName)
	}

	if err := appdir.EnsureStateDir(); err != nil {
		return nil, err
	}

	cfg, err := config.Open(appdir.EngineConfigPath())
	if err != nil {
		return nil, fmt.Errorf("open config: %w", err)
	}
	store, err := lists.Open(appdir.ListsDir())
	if err != nil {
		return nil, fmt.Errorf("open lists: %w", err)
	}
	// Apply the saved Game Filter settings before the dispatch is wired, so
	// the first engine start (manual, autostart or probe) expands the saved
	// mode and port ranges.
	_ = eng.SetGameFilter(cfg.Get().GameFilter)
	dispatch := helper.NewDispatch(eng, cfg, store, contract.HelperVersion)

	addr := opts.socket
	if addr == "" {
		addr = appdir.SocketAddress()
	}

	srv := server.New(addr, dispatch, logger)
	if err := srv.Listen(); err != nil {
		return nil, err
	}
	return &helperRuntime{
		engine:   eng,
		config:   cfg,
		dispatch: dispatch,
		server:   srv,
		logger:   logger,
		addr:     addr,
	}, nil
}

// startAutostart launches the startup strategy when autoStart is enabled. The
// startup strategy is the last probe recommendation when it still exists,
// otherwise the selected strategy.
func (r *helperRuntime) startAutostart(ctx context.Context) {
	cfg := r.config.Get()
	if !cfg.AutoStart {
		return
	}
	strategy := helper.StartupStrategy(cfg)
	r.logger.Info("engine autoStart is enabled; starting engine", "strategy", strategy)
	go func() {
		if err := r.engine.Start(ctx, strategy); err != nil && !errors.Is(err, context.Canceled) {
			r.logger.Error("autoStart failed", "error", err)
		}
	}()
}

// vpnStopMessage is the journal line connected clients see when a SenAWG VPN
// tunnel comes up and the helper turns the bypass off.
const vpnStopMessage = "SenAWG VPN включён — обход выключен"

// startVPNMonitor starts the SenAWG watchdog: when the VPN comes up while the
// bypass engine is running, the helper stops the engine and says so in the
// journal. It runs for both the console helper and the Windows service, so
// the bypass also switches off when the GUI is closed. It stops with ctx.
func (r *helperRuntime) startVPNMonitor(ctx context.Context) {
	monitor := &helper.VPNMonitor{
		Engine: r.engine,
		ProbeBusy: func() bool {
			return r.dispatch.Probe != nil && r.dispatch.Probe.Running()
		},
		OnStop: func(status engine.Status) {
			r.logger.Info("SenAWG VPN is active; bypass engine stopped",
				"strategy", status.StrategyID, "backend", status.Backend)
			r.dispatch.EngineLog(vpnStopMessage)
		},
		Log: func(message string) {
			r.logger.Debug(message)
		},
	}
	go monitor.Run(ctx)
}

func serve(args []string) error {
	opts, err := parseServeFlags("serve", args)
	if err != nil {
		return err
	}
	logger := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelInfo}))
	rt, err := newHelperRuntime(opts, logger)
	if err != nil {
		return err
	}
	logger.Info("helper listening", "addr", rt.addr, "engine", rt.engine.Status().Backend, "assets", appdir.Zapret2Dir(), "pid", os.Getpid())

	signalCtx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	ctx, cancel := context.WithCancel(signalCtx)
	defer cancel()
	rt.dispatch.Shutdown = cancel

	rt.startAutostart(ctx)
	rt.startVPNMonitor(ctx)

	err = rt.server.Serve(ctx)
	_ = rt.server.Close()
	if err != nil {
		return err
	}
	logger.Info("helper stopped")
	return nil
}

// resolvedTarget returns the install directory a command operates on: the
// --target flag value, or the platform default when it is empty. The
// installer log lives in this directory.
func resolvedTarget(target string) string {
	if target == "" {
		return setup.DefaultTarget()
	}
	return target
}

// hasInstalledManifest reports whether target already has an install.json,
// i.e. the machine has an installation (update/reinstall) rather than a first
// install.
func hasInstalledManifest(target string) bool {
	info, err := os.Stat(filepath.Join(target, setup.ManifestName))
	return err == nil && !info.IsDir()
}

// setupLogDir picks the primary installer.log folder for `setup`: the folder
// holding the setup file on a first install (so the log lands next to the
// downloaded SenBoost-Setup.exe and ProgramData\SenBoost stays untouched),
// the install target for updates/reinstalls and for CLI runs without
// --installer-dir.
func setupLogDir(target, installerDir string) string {
	if installerDir != "" && !hasInstalledManifest(target) {
		return installerDir
	}
	return target
}

// newInstallerReporter opens the JSONL progress reporter and attaches the
// installer logs for command: primary logDir/installer.log (logDir empty =
// temp diagnostic log only, used by remove) plus the temp diagnostic mirror;
// the session header records target. Opening logs is best-effort: a failure
// disables only the logs (one warning on stderr) and never the command
// itself. create is true for setup (which may create the log dir) and false
// for remove/service commands (logging only into an existing dir).
func newInstallerReporter(progressPath, logDir, target, command string, create bool) (*setup.Reporter, error) {
	rep, err := setup.NewReporter(progressPath)
	if err != nil {
		return nil, err
	}
	if logErr := rep.EnableInstallerLogAt(logDir, target, command, create); logErr != nil {
		fmt.Fprintf(os.Stderr, "senboost-helper: %s: installer log disabled: %v\n", command, logErr)
	}
	return rep, nil
}

func install(args []string) error {
	fs := flag.NewFlagSet("setup", flag.ContinueOnError)
	target := fs.String("target", "", "install directory (default: platform path)")
	installerDir := fs.String("installer-dir", "", "folder holding the setup file; a first install writes installer.log there")
	stateDir := fs.String("state-dir", "", "GUI state directory the installed service should use (Linux)")
	source := fs.String("source", "", "helper binary to install (default: this executable)")
	app := fs.String("app", "", "GUI binary to install (default: sibling senboost)")
	assets := fs.String("assets", "", "optional assets directory")
	shortcuts := fs.Bool("shortcuts", false, "create Start Menu shortcuts (Windows)")
	desktopShortcut := fs.Bool("desktop-shortcut", false, "also create the desktop shortcut (Windows)")
	progressPath := fs.String("progress", "", "JSONL progress file")
	serveAfter := fs.Bool("serve", false, "after a successful install keep the installed helper serving")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *stateDir != "" {
		// The Linux systemd unit runs the helper as the installing user and
		// must serve the same socket / engine.json the GUI uses.
		_ = os.Setenv(appdir.EnvStateDir, *stateDir)
	}
	resolved := resolvedTarget(*target)
	// First install (no install.json in the target yet): the session log goes
	// to the installer folder when given, never into the fresh target.
	// Updates/reinstalls and plain CLI runs keep the target log.
	logDir := setupLogDir(resolved, *installerDir)
	rep, err := newInstallerReporter(*progressPath, logDir, resolved, "setup", true)
	if err != nil {
		return err
	}
	defer rep.Close()
	rep.Logf("invocation: senboost-helper setup target=%s logDir=%s installerDir=%q firstInstall=%v",
		resolved, logDir, *installerDir, !hasInstalledManifest(resolved))

	appSource := *app
	if appSource == "" {
		appSource = siblingApp()
	}
	manifest, err := setup.Install(setup.Options{
		Target:          *target,
		Source:          *source,
		AppSource:       appSource,
		AssetsDir:       *assets,
		Shortcuts:       *shortcuts,
		DesktopShortcut: *desktopShortcut,
		Version:         contract.HelperVersion,
		Progress:        rep,
	})
	if err == nil && *serveAfter {
		// Leave the newly installed helper running: as the registered Windows
		// service, or (without one) as a child of this elevated process that
		// inherits the admin token without a second UAC prompt.
		if serveErr := serveInstalledHelper(manifest.HelperPath); serveErr != nil {
			fmt.Fprintln(os.Stderr, "senboost-helper: start installed helper:", serveErr)
			rep.Logf("start installed helper failed: %v", serveErr)
		} else {
			rep.Logf("installed helper is serving")
		}
	}
	rep.Finish(err)
	if err != nil {
		return err
	}
	fmt.Printf("installed helper %s to %s\n", manifest.Version, manifest.Target)
	return nil
}

func remove(args []string) error {
	fs := flag.NewFlagSet("remove", flag.ContinueOnError)
	target := fs.String("target", "", "install directory (default: platform path)")
	stateDir := fs.String("state-dir", "", "GUI state directory the installed service should use (Linux)")
	progressPath := fs.String("progress", "", "JSONL progress file")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *stateDir != "" {
		_ = os.Setenv(appdir.EnvStateDir, *stateDir)
	}
	// Uninstall logs only to the temp diagnostic copy: no logDir means no
	// <target>/installer.log is opened or created (setup.Remove deletes an
	// old one so the target folder can be removed cleanly). The header still
	// records the target being removed.
	rep, err := newInstallerReporter(*progressPath, "", resolvedTarget(*target), "remove", false)
	if err != nil {
		return err
	}
	defer rep.Close()
	rep.Logf("invocation: senboost-helper remove target=%s (log: temp diagnostic only)", resolvedTarget(*target))

	err = setup.Remove(setup.Options{Target: *target, Progress: rep})
	rep.Finish(err)
	return err
}

func serviceInstall(args []string) error {
	fs := flag.NewFlagSet("service-install", flag.ContinueOnError)
	target := fs.String("target", "", "install directory (default: platform path)")
	progressPath := fs.String("progress", "", "JSONL progress file")
	if err := fs.Parse(args); err != nil {
		return err
	}
	rep, err := newInstallerReporter(*progressPath, resolvedTarget(*target), resolvedTarget(*target), "service-install", false)
	if err != nil {
		return err
	}
	defer rep.Close()

	runErr := func() error {
		rep.Step("prepare", 10, "проверка установки")
		rep.Step("service", 65, "регистрация службы")
		if err := setup.InstallService(*target, rep); err != nil {
			return err
		}
		rep.Step("start-service", 85, "запуск службы")
		return nil
	}()
	rep.FinishWith(runErr, "служба установлена")
	return runErr
}

func serviceRemove(args []string) error {
	fs := flag.NewFlagSet("service-remove", flag.ContinueOnError)
	target := fs.String("target", "", "install directory (default: platform path)")
	progressPath := fs.String("progress", "", "JSONL progress file")
	if err := fs.Parse(args); err != nil {
		return err
	}
	rep, err := newInstallerReporter(*progressPath, resolvedTarget(*target), resolvedTarget(*target), "service-remove", false)
	if err != nil {
		return err
	}
	defer rep.Close()

	runErr := func() error {
		rep.Step("stop-service", 20, "остановка службы")
		rep.Step("remove-service", 60, "удаление службы")
		if err := setup.RemoveService(*target, rep); err != nil {
			return err
		}
		return nil
	}()
	rep.FinishWith(runErr, "служба удалена")
	return runErr
}

func serviceEnable(args []string) error {
	fs := flag.NewFlagSet("service-enable", flag.ContinueOnError)
	target := fs.String("target", "", "install directory (default: platform path)")
	progressPath := fs.String("progress", "", "JSONL progress file")
	if err := fs.Parse(args); err != nil {
		return err
	}
	rep, err := newInstallerReporter(*progressPath, resolvedTarget(*target), resolvedTarget(*target), "service-enable", false)
	if err != nil {
		return err
	}
	defer rep.Close()

	runErr := func() error {
		rep.Step("prepare", 10, "проверка установки")
		rep.Step("enable-service", 50, "включение автозапуска")
		if err := setup.EnableService(*target, rep); err != nil {
			return err
		}
		rep.Step("start-service", 80, "запуск службы")
		return nil
	}()
	rep.FinishWith(runErr, "служба включена")
	return runErr
}

func serviceDisable(args []string) error {
	fs := flag.NewFlagSet("service-disable", flag.ContinueOnError)
	target := fs.String("target", "", "install directory (default: platform path)")
	progressPath := fs.String("progress", "", "JSONL progress file")
	if err := fs.Parse(args); err != nil {
		return err
	}
	rep, err := newInstallerReporter(*progressPath, resolvedTarget(*target), resolvedTarget(*target), "service-disable", false)
	if err != nil {
		return err
	}
	defer rep.Close()

	runErr := func() error {
		rep.Step("stop-service", 25, "остановка службы")
		rep.Step("disable-service", 60, "отключение службы")
		if err := setup.DisableService(*target, rep); err != nil {
			return err
		}
		return nil
	}()
	rep.FinishWith(runErr, "служба выключена")
	return runErr
}

func smoke(args []string) error {
	fs := flag.NewFlagSet("smoke", flag.ContinueOnError)
	socket := fs.String("socket", "", "socket path / named pipe")
	cycle := fs.Bool("cycle", false, "exercise up/down state transitions")
	if err := fs.Parse(args); err != nil {
		return err
	}
	addr := *socket
	if addr == "" {
		addr = appdir.SocketAddress()
	}

	conn, err := server.Dial(addr, 3*time.Second)
	if err != nil {
		return fmt.Errorf("dial %s: %w", addr, err)
	}
	defer conn.Close()

	client := &smokeClient{conn: conn, dec: json.NewDecoder(bufio.NewReader(conn))}
	hello, err := client.call(contract.Request{Seq: 1, Cmd: contract.CmdHello, Protocol: contract.ProtocolVersion, PID: os.Getpid()})
	if err != nil {
		return err
	}
	if !hello.OK {
		return fmt.Errorf("hello failed: %s %s", hello.Code, hello.Message)
	}
	fmt.Printf("hello ok: helper %s pid %d protocol %d\n", hello.HelperVersion, hello.HelperPID, hello.Protocol)

	if !*cycle {
		return nil
	}

	status, err := client.call(contract.Request{Seq: 2, Cmd: contract.CmdStatus})
	if err != nil {
		return err
	}
	fmt.Printf("status: %s/%s\n", status.Status.State, status.Status.Backend)

	up, err := client.call(contract.Request{Seq: 3, Cmd: contract.CmdUp, StrategyID: "fake-a"})
	if err != nil {
		return err
	}
	if !up.OK {
		return fmt.Errorf("up failed: %s %s", up.Code, up.Message)
	}
	fmt.Printf("up ok: state=%s strategy=%s pid=%d\n", up.Status.State, up.Status.StrategyID, up.Status.EnginePID)

	down, err := client.call(contract.Request{Seq: 4, Cmd: contract.CmdDown})
	if err != nil {
		return err
	}
	if !down.OK {
		return fmt.Errorf("down failed: %s %s", down.Code, down.Message)
	}
	fmt.Printf("down ok: state=%s\n", down.Status.State)
	return nil
}

type smokeClient struct {
	conn net.Conn
	enc  *json.Encoder
	dec  *json.Decoder
}

func (c *smokeClient) call(req contract.Request) (contract.Response, error) {
	if c.enc == nil {
		c.enc = json.NewEncoder(c.conn)
	}
	_ = c.conn.SetDeadline(time.Now().Add(10 * time.Second))
	if err := c.enc.Encode(req); err != nil {
		return contract.Response{}, err
	}
	var resp contract.Response
	if err := c.dec.Decode(&resp); err != nil {
		return contract.Response{}, err
	}
	return resp, nil
}
