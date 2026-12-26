// Command pm is a local project-management dashboard that answers questions
// from each project's own documents, using the user's Claude Code.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"strconv"
	"syscall"
	"time"

	"projectmanager/internal/agent"
	"projectmanager/internal/core"
	"projectmanager/internal/doctor"
	"projectmanager/internal/extension"
	"projectmanager/internal/ingest"
	"projectmanager/internal/mcpserver"
	"projectmanager/internal/ocr"
	"projectmanager/internal/rc"
	"projectmanager/internal/server"
	"projectmanager/internal/store"
	"projectmanager/internal/update"
	"projectmanager/internal/vault"
)

// version is set at build time.
var version = "dev"

const usage = `pm - project management dashboard with answers from your own documents

  pm [serve] [--port N] [--no-open]   start and open the dashboard
  pm doctor                           check this computer
  pm scan [--force] <slug>            read the documents of one project
  pm backup <file>                    write a copy of the database
  pm rollback [--database]            restore the previous installed program
  pm version

Used by Claude Code, not typed by hand:
  pm mcp (--project N | --portfolio) [--surface rc]
  pm hook stop|tool --project N [--home DIR]

The data folder can be moved with the PM_HOME environment variable.
`

func main() {
	log.SetFlags(log.LstdFlags)
	log.SetOutput(os.Stderr) // stdout belongs to the MCP protocol
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := run(ctx, os.Args[1:], os.Stdin, os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, "pm:", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, args []string, in io.Reader, out io.Writer) error {
	cmd := "serve"
	if len(args) > 0 && args[0] != "" && args[0][0] != '-' {
		cmd, args = args[0], args[1:]
	}
	switch cmd {
	case "version":
		fmt.Fprintln(out, version)
		return nil
	case "schema-version":
		fmt.Fprintln(out, store.SchemaVersion)
		return nil
	case "help":
		fmt.Fprint(out, usage)
		return nil
	case "serve", "doctor", "scan", "backup", "mcp", "hook", "rollback":
	default:
		return fmt.Errorf("unknown command %q\n\n%s", cmd, usage)
	}
	if len(args) == 1 && (args[0] == "-h" || args[0] == "--help" || args[0] == "-help") {
		fmt.Fprint(out, usage)
		return nil
	}
	home, err := dataDir()
	if err != nil {
		return err
	}
	switch cmd {
	case "rollback":
		return runRollback(ctx, home, args, out)
	case "doctor":
		return runDoctor(ctx, home, out)
	case "scan":
		return runScan(ctx, home, args, out)
	case "backup":
		return runBackup(ctx, home, args, out)
	case "mcp":
		return runMCP(ctx, home, args, in, out)
	case "hook":
		return runHook(ctx, home, args, in, out)
	}
	return serve(ctx, home, args, out)
}

// dataDir is PM_HOME or the per-user configuration folder.
func dataDir() (string, error) {
	dir := os.Getenv("PM_HOME")
	if dir == "" {
		base, err := os.UserConfigDir()
		if err != nil {
			return "", fmt.Errorf("find the data folder (set PM_HOME): %w", err)
		}
		dir = filepath.Join(base, "ProjectManager")
	}
	dir, err := filepath.Abs(dir)
	if err != nil {
		return "", err
	}
	return dir, os.MkdirAll(dir, 0o700)
}

func openStore(ctx context.Context, home string) (*store.DB, error) {
	db, err := store.Open(ctx, filepath.Join(home, "pm.db"))
	if err != nil {
		return nil, fmt.Errorf("open the database: %w", err)
	}
	return db, nil
}

func detectOCR(ctx context.Context, home string) (*ocr.Engine, core.OCRInfo, error) {
	eng, info, err := ocr.Detect(ctx, filepath.Join(home, "helper"))
	if info.Engine == "" {
		info.Engine = "none"
	}
	return eng, info, err
}

func executable() (string, error) {
	p, err := os.Executable()
	if err != nil {
		return "", fmt.Errorf("find this program: %w", err)
	}
	return filepath.EvalSymlinks(p)
}

func openBrowser(url string) {
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "darwin":
		cmd = exec.Command("open", url)
	case "windows":
		cmd = exec.Command("rundll32", "url.dll,FileProtocolHandler", url)
	default:
		cmd = exec.Command("xdg-open", url)
	}
	if err := cmd.Start(); err != nil {
		log.Printf("could not open a browser: %v", err)
		return
	}
	go func() { _ = cmd.Wait() }()
}

func useRunning(i server.Instance, open bool, out io.Writer) {
	fmt.Fprintf(out, "pm is already running: %s\n", i.URL())
	if open {
		openBrowser(i.URL())
	}
}

func serve(ctx context.Context, home string, args []string, out io.Writer) error {
	f := flag.NewFlagSet("serve", flag.ContinueOnError)
	port := f.Int("port", 0, "port on 127.0.0.1 (0 = any free port)")
	noOpen := f.Bool("no-open", false, "do not open the browser")
	if err := f.Parse(args); err != nil {
		return err
	}
	lock, other, err := server.WaitInstance(ctx, home)
	if err != nil {
		return err
	}
	if lock == nil {
		useRunning(other, !*noOpen, out)
		return nil
	}
	releaseLock := true
	defer func() {
		if releaseLock {
			server.ReleaseInstance(lock)
		}
	}()
	// A crash can leave a record from the former owner.
	_ = os.Remove(filepath.Join(home, "server.json"))
	db, err := openStore(ctx, home)
	if err != nil {
		return err
	}
	closeDB := true
	defer func() {
		if closeDB {
			_ = db.Close()
		}
	}()
	pmPath, err := executable()
	if err != nil {
		return err
	}
	userHome, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	eng, info, err := detectOCR(ctx, home)
	if err != nil {
		log.Printf("OCR is not available: %v", err)
	}

	want, fixed := *port, *port != 0
	if !fixed {
		if v, err := db.Setting(ctx, "port"); err == nil {
			want, _ = strconv.Atoi(v)
		}
	}
	listener, got, err := server.Listen(want)
	if err != nil && !fixed {
		listener, got, err = server.Listen(0)
	}
	if err != nil {
		return fmt.Errorf("listen on port %d: %w", want, err)
	}
	defer listener.Close()
	token, err := server.NewToken()
	if err != nil {
		return err
	}

	if err := db.RecoverSetupRuns(ctx); err != nil {
		return err
	}
	if err := db.AbortRunningTurns(ctx); err != nil {
		log.Printf("close interrupted turns: %v", err)
	}
	_ = os.RemoveAll(filepath.Join(home, "run")) // leftovers of a crash

	syncer := server.NewSyncer(vault.New(db), 0)
	ingestor := ingest.New(db, eng, syncer.Request)
	manager := agent.NewManager(agent.Config{Store: db, Home: home, PMPath: pmPath, OnDone: syncer.Request})
	restart := make(chan struct{}, 1)
	app := server.New(server.Options{Store: db, Ingestor: ingestor, Vault: syncer, Agent: manager, OCR: info,
		Home: home, ProjectsDir: filepath.Join(userHome, "ProjectManager"), UserHome: userHome,
		PMPath: pmPath, Version: version, Token: token, Launch: rc.Launch, Updater: update.ServingClient(), Restart: func() { restart <- struct{}{} }})
	app.SetPort(got)
	// An installed extension gets the files of this version.
	if err := extension.Unpack(filepath.Join(home, "extension")); err != nil {
		log.Printf("write the browser extension: %v", err)
	}
	app.LoadUpdate(ctx)
	web := app.HTTPServer()
	served := make(chan error, 1)
	go func() { served <- web.Serve(listener) }()

	me := server.Instance{Port: got, PID: os.Getpid(), Token: token}
	if err := server.PublishInstance(lock, me); err != nil {
		web.Close()
		manager.Close()
		syncer.Close()
		return err
	}

	work, stopWork := context.WithCancel(context.Background())
	defer stopWork()
	checked := make(chan struct{})
	go func() { defer close(checked); app.CheckUpdates(work) }()
	ingested := make(chan struct{})
	go func() {
		defer close(ingested)
		if err := ingestor.Run(work); err != nil && !errors.Is(err, context.Canceled) {
			log.Printf("document worker stopped: %v", err)
		}
	}()

	fmt.Fprintf(out, "pm is running: %s\nPress Ctrl+C to stop.\n", me.URL())
	if !*noOpen {
		openBrowser(me.URL())
	}

	restarting := false
	select {
	case <-ctx.Done():
	case <-restart:
		restarting = true
	case err = <-served:
		if errors.Is(err, http.ErrServerClosed) {
			err = nil
		}
	}
	shutdown, cancel := context.WithTimeout(context.Background(), 9*time.Second)
	defer cancel()
	app.Stop()
	stopWork()
	shut := make(chan struct{})
	go func() {
		defer close(shut)
		if err := web.Shutdown(shutdown); err != nil {
			_ = web.Close()
		}
	}()
	synced := make(chan struct{})
	go func() { defer close(synced); syncer.Close() }()
	managed := make(chan struct{})
	go func() { defer close(managed); manager.Close() }()
	for _, done := range []<-chan struct{}{shut, ingested, synced, managed, checked} {
		select {
		case <-done:
		case <-shutdown.Done():
		}
	}
	if shutdown.Err() != nil {
		log.Print("shutdown deadline reached")
		// Keep the database and lease open until process exit if a worker
		// could still be using them.
		closeDB, releaseLock = false, false
		return errors.Join(err, shutdown.Err())
	}
	select {
	case <-restart:
		restarting = true
	default:
	}
	if restarting {
		if err := db.Close(); err != nil {
			return err
		}
		closeDB = false
		server.ReleaseInstance(lock)
		releaseLock = false
		restartArgs := []string{"serve", "--port", strconv.Itoa(got)}
		if *noOpen {
			restartArgs = append(restartArgs, "--no-open")
		}
		if err := update.Restart(pmPath, restartArgs); err != nil {
			return fmt.Errorf("restart pm: %w", err)
		}
	}

	return err
}

func runDoctor(ctx context.Context, home string, out io.Writer) error {
	in := doctor.Input{DataDir: home}
	configured := ""
	db, err := openStore(ctx, home)
	if err != nil {
		in.Database = err
	} else {
		defer db.Close()
		configured, in.Database = db.Setting(ctx, "claude_path")
	}
	in.Agent = agent.Probe(ctx, configured)
	_, in.OCR, in.OCRErr = detectOCR(ctx, home)
	if !doctor.Print(out, doctor.Run(in)) {
		return errors.New("some checks failed")
	}
	return nil
}

func runScan(ctx context.Context, home string, args []string, out io.Writer) error {
	f := flag.NewFlagSet("scan", flag.ContinueOnError)
	force := f.Bool("force", false, "read unchanged files again")
	if err := f.Parse(args); err != nil {
		return err
	}
	if f.NArg() != 1 {
		return errors.New("usage: pm scan [--force] <slug>")
	}
	db, err := openStore(ctx, home)
	if err != nil {
		return err
	}
	defer db.Close()
	projects, err := db.Projects(ctx, true)
	if err != nil {
		return err
	}
	var id int64
	for _, p := range projects {
		if p.Slug == f.Arg(0) {
			id = p.ID
		}
	}
	if id == 0 {
		return fmt.Errorf("no project has the slug %q", f.Arg(0))
	}
	eng, _, err := detectOCR(ctx, home)
	if err != nil {
		log.Printf("OCR is not available: %v", err)
	}
	work, stop := context.WithCancel(ctx)
	defer stop()
	finished := false
	ingestor := ingest.New(db, eng, func(int64) { finished = true; stop() })
	ingestor.Request(id, *force)
	if err := ingestor.Run(work); err != nil && !errors.Is(err, context.Canceled) {
		return err
	}
	if !finished {
		return errors.New("the scan was interrupted")
	}
	s := ingestor.Status(id)
	fmt.Fprintf(out, "files %d, read %d, failed %d\n", s.Total, s.Processed, s.Failed)
	if s.Error != "" {
		fmt.Fprintln(out, s.Error)
	}
	syncCtx, stopSync := context.WithTimeout(ctx, core.VaultSyncTimeout)
	defer stopSync()
	res, err := vault.New(db).Sync(syncCtx, id)
	if err != nil {
		return fmt.Errorf("update the vault: %w", err)
	}
	fmt.Fprintf(out, "vault: written %d, removed %d, kept %d\n", res.Written, res.Removed, len(res.Kept))
	return nil
}

func runBackup(ctx context.Context, home string, args []string, out io.Writer) error {
	if len(args) != 1 {
		return errors.New("usage: pm backup <file>")
	}
	path, err := filepath.Abs(args[0])
	if err != nil {
		return err
	}
	db, err := openStore(ctx, home)
	if err != nil {
		return err
	}
	defer db.Close()
	if err := db.Backup(ctx, path); err != nil {
		if errors.Is(err, core.ErrConflict) {
			return fmt.Errorf("%s already exists", path)
		}
		return err
	}
	fmt.Fprintln(out, "backup written to", path)
	return nil
}

func runMCP(ctx context.Context, home string, args []string, in io.Reader, out io.Writer) error {
	f := flag.NewFlagSet("mcp", flag.ContinueOnError)
	project := f.Int64("project", 0, "project id")
	portfolio := f.Bool("portfolio", false, "all projects, read only")
	surface := f.String("surface", "", "rc for Remote Control")
	setupID := f.Int64("setup", 0, "setup run id")
	batch := f.Int("batch", 0, "setup batch number")
	if err := f.Parse(args); err != nil {
		return err
	}
	if (*project > 0) == *portfolio || *surface != "" && (*surface != "rc" || *portfolio) || (*setupID != 0 || *batch != 0) && (*project <= 0 || *surface != "" || *setupID <= 0 || *batch < 1 || *batch > 4 || os.Getenv("PM_SESSION_ID") == "") {
		return errors.New("usage: pm mcp (--project N [--surface rc] | --portfolio)")
	}
	db, err := openStore(ctx, home)
	if err != nil {
		return err
	}
	if *project > 0 {
		if _, err := db.Project(ctx, *project); err != nil {
			_ = db.Close()
			return fmt.Errorf("project %d: %w", *project, err)
		}
	}
	done := make(chan error, 1)
	go func() {
		err := mcpserver.Serve(ctx, mcpserver.Config{Store: db, ProjectID: *project, Portfolio: *portfolio, RC: *surface == "rc", SetupID: *setupID, SetupBatch: *batch,
			SessionID: os.Getenv("PM_SESSION_ID"), TurnID: os.Getenv("PM_TURN_ID"), Version: version}, in, out)
		done <- errors.Join(err, db.Close())
	}()
	select {
	case err := <-done:
		return err
	case <-ctx.Done():
		return nil
	}
}

// runHook serves Remote Control. A broken answer check must not stop the user's
// conversation, but a broken tool check must refuse the tool.
func runHook(ctx context.Context, home string, args []string, in io.Reader, out io.Writer) error {
	if len(args) > 0 && args[0] == "tool" {
		return rc.ToolHook(in, out)
	}
	err := func() error {
		if len(args) == 0 || args[0] != "stop" {
			return errors.New("usage: pm hook stop|tool --project N")
		}
		f := flag.NewFlagSet("hook stop", flag.ContinueOnError)
		project := f.Int64("project", 0, "project id")
		f.StringVar(&home, "home", home, "data folder")
		if err := f.Parse(args[1:]); err != nil {
			return err
		}
		if *project <= 0 {
			return errors.New("--project is required")
		}
		db, err := openStore(ctx, home)
		if err != nil {
			return err
		}
		defer db.Close()
		return rc.StopHook(ctx, db, home, *project, in, out)
	}()
	if err != nil {
		log.Printf("hook: %v", err)
	}
	return nil
}
