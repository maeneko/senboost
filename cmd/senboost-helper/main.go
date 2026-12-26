// Command senboost-helper is the privileged side of SenBoost.
//
//	senboost-helper serve [--engine=auto|fake] [--socket PATH]
//	senboost-helper setup [--target DIR] [--source FILE] [--app FILE] [--assets DIR] [--shortcuts] [--desktop-shortcut] [--progress FILE] [--serve]
//	senboost-helper remove [--target DIR] [--progress FILE]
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
	case "setup":
		return install(args[1:])
	case "remove":
		return remove(args[1:])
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
  setup [--target DIR] [--app F] [--progress F] [--serve] install app + helper + service stub
  remove [--target DIR] [--progress F]        remove the installation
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

func serve(args []string) error {
	fs := flag.NewFlagSet("serve", flag.ContinueOnError)
	engineName := fs.String("engine", "auto", "engine backend: auto (winws2 on Windows, fake elsewhere) or fake")
	socket := fs.String("socket", "", "socket path / named pipe (default: state dir)")
	if err := fs.Parse(args); err != nil {
		return err
	}

	var eng engine.Engine
	switch *engineName {
	case "auto":
		eng = engine.New(engine.Config{AssetsDir: appdir.Zapret2Dir()})
	case "fake":
		eng = engine.NewFake()
	default:
		return fmt.Errorf("unsupported engine %q: use auto or fake", *engineName)
	}

	if err := appdir.EnsureStateDir(); err != nil {
		return err
	}

	cfg, err := config.Open(appdir.EngineConfigPath())
	if err != nil {
		return fmt.Errorf("open config: %w", err)
	}
	store, err := lists.Open(appdir.ListsDir())
	if err != nil {
		return fmt.Errorf("open lists: %w", err)
	}
	// Apply the saved Game Filter settings before the dispatch is wired, so
	// the first engine start (manual, autostart or probe) expands the saved
	// mode and port ranges.
	_ = eng.SetGameFilter(cfg.Get().GameFilter)
	dispatch := helper.NewDispatch(eng, cfg, store, contract.HelperVersion)

	addr := *socket
	if addr == "" {
		addr = appdir.SocketAddress()
	}

	logger := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelInfo}))
	srv := server.New(addr, dispatch, logger)
	if err := srv.Listen(); err != nil {
		return err
	}
	logger.Info("helper listening", "addr", addr, "engine", eng.Status().Backend, "assets", appdir.Zapret2Dir(), "pid", os.Getpid())

	signalCtx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	ctx, cancel := context.WithCancel(signalCtx)
	defer cancel()
	dispatch.Shutdown = cancel

	if cfg.Get().AutoStart {
		go func() {
			logger.Info("engine autoStart is enabled; starting engine", "strategy", cfg.Get().StrategyID)
			if err := eng.Start(ctx, cfg.Get().StrategyID); err != nil && !errors.Is(err, context.Canceled) {
				logger.Error("autoStart failed", "error", err)
			}
		}()
	}

	err = srv.Serve(ctx)
	_ = srv.Close()
	if err != nil {
		return err
	}
	logger.Info("helper stopped")
	return nil
}

func install(args []string) error {
	fs := flag.NewFlagSet("setup", flag.ContinueOnError)
	target := fs.String("target", "", "install directory (default: platform path)")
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
	rep, err := setup.NewReporter(*progressPath)
	if err != nil {
		return err
	}
	defer rep.Close()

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
		// Leave the newly installed helper running as a child of this
		// elevated process: it inherits the admin token, so the GUI can
		// connect without triggering a second UAC prompt.
		if serveErr := serveInstalledHelper(manifest.HelperPath); serveErr != nil {
			fmt.Fprintln(os.Stderr, "senboost-helper: start installed helper:", serveErr)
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
	progressPath := fs.String("progress", "", "JSONL progress file")
	if err := fs.Parse(args); err != nil {
		return err
	}
	rep, err := setup.NewReporter(*progressPath)
	if err != nil {
		return err
	}
	defer rep.Close()

	err = setup.Remove(setup.Options{Target: *target, Progress: rep})
	rep.Finish(err)
	return err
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
