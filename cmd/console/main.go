// Command console is the Console: it joins the tailnet as its own device through tsnet and serves
// the page and its API over HTTPS, to the Laptop and Phone only.
//
//	console --state-dir ~/Library/Application\ Support/Console/tsnet --allow my-laptop,my-phone
//
// For local development and the Playwright tests there is a loopback-only mode that skips tsnet and
// treats every request as one device:
//
//	console --dev-listen 127.0.0.1:47700 --dev-device laptop --allow laptop --bin-dir ./fakes --config .dev/config.json
package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"tailscale.com/tsnet"

	"github.com/darukristian16/mac-remote-dev/internal/caller"
	"github.com/darukristian16/mac-remote-dev/internal/config"
	"github.com/darukristian16/mac-remote-dev/internal/health"
	"github.com/darukristian16/mac-remote-dev/internal/hooksetup"
	"github.com/darukristian16/mac-remote-dev/internal/hostprog"
	"github.com/darukristian16/mac-remote-dev/internal/inbox"
	"github.com/darukristian16/mac-remote-dev/internal/local"
	"github.com/darukristian16/mac-remote-dev/internal/projects"
	"github.com/darukristian16/mac-remote-dev/internal/push"
	"github.com/darukristian16/mac-remote-dev/internal/quick"
	"github.com/darukristian16/mac-remote-dev/internal/server"
	"github.com/darukristian16/mac-remote-dev/internal/services"
	"github.com/darukristian16/mac-remote-dev/internal/sessions"
	"github.com/darukristian16/mac-remote-dev/internal/transcripts"
	"github.com/darukristian16/mac-remote-dev/web"
)

var version = "dev" // set with -ldflags "-X main.version=..."

func main() {
	if len(os.Args) > 1 {
		switch os.Args[1] {
		case "hook":
			os.Exit(runHook(os.Args[2:]))
		case "hooks":
			os.Exit(runHooks(os.Args[2:]))
		case "trust-uploads":
			os.Exit(runTrustUploads(os.Args[2:]))
		case "off", "on", "status":
			os.Exit(runPower(os.Args[1], os.Args[2:]))
		case "menubar":
			os.Exit(runMenubar(os.Args[2:]))
		}
	}
	var (
		stateDir  = flag.String("state-dir", "", "persistent folder for the tsnet node's state (required unless --dev-listen); never a temp folder")
		hostname  = flag.String("hostname", "console", "the Console's device name on the tailnet")
		allow     = flag.String("allow", "", "comma-separated tailnet machine names that may use the Console (the Laptop and the Phone)")
		binDir    = flag.String("bin-dir", "", "run external programs (docker, tmux, claude, launchctl, tailscale, git, ps, osascript, open, df, top, sysctl) from this folder instead of the Host's")
		devListen = flag.String("dev-listen", "", "skip tsnet and listen on this loopback address (development and tests only)")
		devDevice = flag.String("dev-device", "", "with --dev-listen: the device every request comes from")
		heartbeat = flag.Duration("heartbeat", 15*time.Second, "interval of the live stream's ping")
		confPath  = flag.String("config", "", "the central Console config file (default: config.json next to --state-dir; required with --dev-listen)")
		homeDir   = flag.String("home", "", "the owner's home folder, ~ (default: the current user's; tests only)")
		uploads   = flag.String("uploads", "", "the folder files sent from the page land in, one folder per session (default: ~/Library/Caches/Console/uploads, so macOS may clear it)")
		hookSock  = flag.String("hook-socket", "", "the Host-only socket `console hook` sends Claude Code's hook events to (default: console.sock next to the config file)")
	)
	flag.Parse()
	log.SetFlags(log.LstdFlags | log.Lmsgprefix)
	log.SetPrefix("console: ")

	names := splitList(*allow)
	if len(names) == 0 {
		log.Fatal("--allow is required: the tailnet machine names of the Laptop and the Phone")
	}
	progs := hostprog.Defaults()
	if *binDir != "" {
		abs, err := filepath.Abs(*binDir)
		if err != nil {
			log.Fatal(err)
		}
		progs = hostprog.InDir(abs)
	}
	spa, err := web.FS()
	if err != nil {
		log.Fatal(err)
	}
	if _, err := fs.Stat(spa, "index.html"); err != nil {
		log.Print("warning: the page is not built into this executable (run `make build`)")
	}
	host, _ := os.Hostname()
	host = strings.TrimSuffix(host, ".local")
	cfg := server.Config{Allow: names, Programs: progs, SPA: spa, HostName: host, Version: version, Heartbeat: *heartbeat}
	var confFile string
	cfg.Projects, confFile, err = openProjects(*confPath, *stateDir, *homeDir, *devListen != "")
	if err != nil {
		log.Fatal(err)
	}
	if *hookSock == "" {
		*hookSock = filepath.Join(filepath.Dir(confFile), "console.sock")
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	setLocale()

	// Claude sessions run in tmux sessions that outlive the Console; a restarted Console takes over
	// the ones still running (ADR 0006).
	cfg.Hub = server.NewHub()
	if *uploads == "" {
		*uploads = defaultUploads(cfg.Projects.Home())
	}
	// Without its file the Console still serves; the page says notifications are not available.
	var onEvent func(sessions.Event)
	var notices *server.Notices
	if p, err := push.Open(filepath.Join(filepath.Dir(confFile), "push.json")); err != nil {
		log.Printf("warning: %v; no notifications until this is fixed", err)
	} else {
		cfg.Push = p
		notices = server.NewNotices(ctx, p, cfg.Projects.Home())
		onEvent = notices.Session
	}
	cfg.Inbox = inbox.Open(filepath.Join(filepath.Dir(confFile), "inbox.json"), func() { cfg.Hub.Notify("inbox") })
	so := services.Options{Docker: progs[hostprog.Docker], State: filepath.Join(filepath.Dir(confFile), "services.json"),
		OnChange: func() { cfg.Hub.Notify("services"); cfg.Inbox.SyncServices(cfg.Services.List()) }}
	if notices != nil {
		so.OnEvent = notices.Service
	}
	cfg.Services = services.New(so)
	go cfg.Services.Run(ctx)
	ho := health.Options{Programs: progs, Home: cfg.Projects.Home(), OnChange: func() { cfg.Hub.Notify("health"); cfg.Inbox.SyncHealth(cfg.Health.Snapshot()) }}
	if notices != nil {
		ho.OnEvent = notices.Host
	}
	cfg.Health = health.New(ho)
	go cfg.Health.Run(ctx)
	qo := quick.Options{Programs: progs, Store: cfg.Projects.Store(), Dir: quickDir(cfg.Projects.Home()), State: filepath.Join(filepath.Dir(confFile), "runs.json"),
		OnChange: func() { cfg.Hub.Notify("runs") }}
	qo.OnEvent = func(r quick.Run) {
		cfg.Inbox.RunFinished(r, cfg.Quick.LastLine(r.ID))
		if notices != nil {
			notices.Run(r)
		}
	}
	cfg.Quick = quick.New(qo)
	go cfg.Quick.Run(ctx)
	cfg.Sessions = sessions.New(sessions.Options{Programs: progs, OnEvent: onEvent, OnChange: func() { cfg.Hub.Notify("sessions") },
		ProjectOf: cfg.Projects.Of, Board: filepath.Join(filepath.Dir(confFile), "sessions.json"), Uploads: *uploads,
		Home: cfg.Projects.Home()})
	go cfg.Sessions.Run(ctx)
	cfg.Transcripts = transcripts.New(filepath.Join(cfg.Projects.Home(), ".claude", "projects"))

	// Claude Code's hooks report every session's status over a socket only the owner can open.
	// Without it the Console still serves (it is the owner's way in); the board then shows no status.
	if ln, err := local.Listen(*hookSock); err != nil {
		log.Printf("warning: hook socket: %v; the Sessions board gets no status until this is fixed", err)
	} else {
		defer os.Remove(*hookSock)
		go func() {
			if err := local.Serve(ctx, ln, local.Handler(local.Combine(cfg.Sessions, cfg.Quick))); err != nil {
				log.Printf("hook socket: %v", err)
			}
		}()
		log.Printf("hook socket: %s", *hookSock)
	}

	if *devListen != "" {
		if err := runDev(ctx, cfg, *devListen, *devDevice); err != nil {
			log.Fatal(err)
		}
		return
	}
	if err := runTailnet(ctx, cfg, *stateDir, *hostname); err != nil {
		log.Fatal(err)
	}
}

// setLocale gives the Console the UTF-8 character type launchd does not: without it tmux prints tabs
// and non-ASCII as "_", and the tmux sessions the Console starts (and the Claude sessions in them)
// would not be UTF-8. The owner's terminal sets one; set the character type the same way, without
// choosing a language.
func setLocale() {
	if os.Getenv("LC_ALL") == "" && os.Getenv("LC_CTYPE") == "" && os.Getenv("LANG") == "" {
		os.Setenv("LC_CTYPE", "UTF-8")
	}
}

// openProjects opens the central config and the Projects list. The config defaults to the folder
// that holds the tsnet state (~/Library/Application Support/Console/config.json), and never lives
// in the folder of discovered repos.
func openProjects(confPath, stateDir, home string, dev bool) (*projects.Service, string, error) {
	if confPath == "" {
		if dev {
			return nil, "", errors.New("--config is required with --dev-listen: the Console config file (e.g. .dev/config.json)")
		}
		if stateDir == "" {
			return nil, "", checkStateDir(stateDir)
		}
		abs, err := filepath.Abs(stateDir)
		if err != nil {
			return nil, "", err
		}
		confPath = filepath.Join(filepath.Dir(abs), "config.json")
	}
	confPath, err := filepath.Abs(confPath)
	if err != nil {
		return nil, "", err
	}
	if home == "" {
		if home, err = os.UserHomeDir(); err != nil {
			return nil, "", err
		}
	}
	store := config.Open(confPath)
	svc, err := projects.New(home, store)
	if err != nil {
		return nil, "", err
	}
	if svc.InProjectsDir(confPath) {
		return nil, "", fmt.Errorf("--config %s is inside %s; keep the Console config outside every Project", confPath, svc.Dir())
	}
	if _, err := store.Get(); err != nil {
		log.Printf("warning: %v", err)
	}
	log.Printf("config: %s", confPath)
	return svc, confPath, nil
}

// projectOf maps the folder a Claude session runs in to the Project holding it: the folder itself or
// the nearest folder above it that is a Project (a worktree lives in <repo>/.claude/worktrees/<name>).
// A folder in no Project stands for itself.
// defaultHookSocket is where the installed Console listens (next to its config).
func defaultHookSocket() string {
	home, _ := os.UserHomeDir()
	return filepath.Join(home, "Library", "Application Support", "Console", "console.sock")
}

// runHook is `console hook`, run by Claude Code for every hook event: it forwards the event with
// $TMUX_PANE and $TMUX to the Console, prints nothing and exits 0. A Console that is off must not
// disturb Claude.
//
// `console hook --wait` is the PermissionRequest hook, whose output Claude Code reads as a decision.
// For a prompt of the main session in an attended run, it waits for the owner's answer on the board
// and prints that; with no answer, for whatever reason, it prints nothing and the terminal goes on
// asking. Any other event it forwards as `console hook` does. It exits 0 in every case too.
func runHook(args []string) int {
	fs := flag.NewFlagSet("hook", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	sock := fs.String("socket", "", "the Console's hook socket")
	wait := fs.Bool("wait", false, "wait for the owner's answer to a permission prompt")
	_ = fs.Parse(args)
	if *sock == "" {
		*sock = os.Getenv("CONSOLE_HOOK_SOCKET")
	}
	if *sock == "" {
		*sock = defaultHookSocket()
	}
	pane, tmux := os.Getenv("TMUX_PANE"), os.Getenv("TMUX")
	var in io.Reader = os.Stdin
	if *wait {
		b, err := io.ReadAll(io.LimitReader(os.Stdin, local.MaxEvent+1))
		if err != nil {
			return 0
		}
		// Nobody is at the terminal of an unattended run, and a subagent's prompt does not show there
		// while its hook runs: neither is held.
		if os.Getenv("CLAUDE_CODE_SESSION_ATTENDED") == "1" && len(b) <= local.MaxEvent && isMainPrompt(b) {
			if d, err := local.Ask(*sock, pane, tmux, b, hookWait); err == nil {
				printDecision(d)
			}
			return 0
		}
		in = bytes.NewReader(b)
	}
	// Claude Code says "0" for an unattended run (claude -p). Unset is left alone: better a
	// notification too many than none.
	if os.Getenv("CLAUDE_CODE_SESSION_ATTENDED") == "0" {
		in = markUnattended(in)
	}
	_ = local.Send(*sock, pane, tmux, in, time.Second)
	return 0
}

// markUnattended adds "console_unattended" to the event in in, so the Console notifies nobody. An
// input it cannot read as an object is passed on as far as it was read.
func markUnattended(in io.Reader) io.Reader {
	b, err := io.ReadAll(io.LimitReader(in, local.MaxEvent+1))
	var ev map[string]json.RawMessage
	if err != nil || len(b) > local.MaxEvent || json.Unmarshal(b, &ev) != nil || ev == nil {
		return bytes.NewReader(b)
	}
	ev["console_unattended"] = json.RawMessage("true")
	marked, err := json.Marshal(ev)
	if err != nil {
		return bytes.NewReader(b)
	}
	return bytes.NewReader(marked)
}

// hookWait is how long `console hook --wait` waits: longer than the Console holds a prompt (590s),
// shorter than the timeout Claude Code gives the hook (600s).
const hookWait = 595 * time.Second

// isMainPrompt reports whether event is a permission prompt of the main session, not a subagent's.
func isMainPrompt(event []byte) bool {
	var ev sessions.HookEvent
	return json.Unmarshal(event, &ev) == nil && ev.Event == "PermissionRequest" && ev.AgentID == ""
}

// printDecision tells Claude Code the owner's answer. For anything but allow or deny it prints
// nothing.
func printDecision(d sessions.Decision) {
	var decision string
	switch d {
	case sessions.Allow:
		decision = `{"behavior":"allow"}`
	case sessions.Deny:
		decision = `{"behavior":"deny","message":"Denied from the Console by the owner."}`
	default:
		return
	}
	fmt.Printf(`{"hookSpecificOutput":{"hookEventName":"PermissionRequest","decision":%s}}`+"\n", decision)
}

// quickDir is where the output of each Quick command run is kept, in Caches like the uploads: macOS
// may clear it, and a run's output is only meant to be read for a while.
func quickDir(home string) string {
	return filepath.Join(home, "Library", "Caches", "Console", "runs")
}

// defaultUploads is where files sent from the page land, one folder per session: in Caches, so
// macOS may clear it, and with no space in its path, so Claude's --add-dir takes it as it is.
func defaultUploads(home string) string {
	return filepath.Join(home, "Library", "Caches", "Console", "uploads")
}

// runTrustUploads is `console trust-uploads [--check] [--claude-state <file>] [--dir <folder>]`, used
// by the setup script: it marks the uploads folder trusted in Claude Code's state file, so a session
// started with --add-dir on its own uploads folder is not asked to trust it. --check only says
// whether it is (exit 0) or not (exit 1).
func runTrustUploads(args []string) int {
	fs := flag.NewFlagSet("trust-uploads", flag.ContinueOnError)
	check := fs.Bool("check", false, "only say whether the folder is trusted: exit 0 if it is, 1 if not")
	state := fs.String("claude-state", "", "Claude Code's state file (default: ~/.claude.json)")
	dir := fs.String("dir", "", "the uploads folder (default: ~/Library/Caches/Console/uploads)")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	home, err := os.UserHomeDir()
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	if *state == "" {
		*state = filepath.Join(home, ".claude.json")
	}
	if *dir == "" {
		*dir = defaultUploads(home)
	}
	if *check {
		ok, err := hooksetup.Trusted(*state, *dir)
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			return 1
		}
		if ok {
			fmt.Printf("%s: trusted\n", *dir)
			return 0
		}
		fmt.Printf("%s: not trusted\n", *dir)
		return 1
	}
	res, err := hooksetup.Trust(*state, *dir)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	switch {
	case !res.Changed:
		fmt.Printf("%s: already trusted\n", *dir)
	case res.Backup != "":
		fmt.Printf("%s: trusted (backup of %s: %s)\n", *dir, *state, res.Backup)
	default:
		fmt.Printf("%s: trusted (%s written)\n", *dir, *state)
	}
	return 0
}

// runHooks is `console hooks install|uninstall [--settings <file>]`, used by the setup script.
func runHooks(args []string) int {
	if len(args) == 0 || (args[0] != "install" && args[0] != "uninstall") {
		fmt.Fprintln(os.Stderr, "usage: console hooks install|uninstall [--settings ~/.claude/settings.json]")
		return 2
	}
	fs := flag.NewFlagSet("hooks", flag.ContinueOnError)
	settings := fs.String("settings", "", "the Claude Code settings file (default: ~/.claude/settings.json)")
	if err := fs.Parse(args[1:]); err != nil {
		return 2
	}
	if *settings == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			return 1
		}
		*settings = filepath.Join(home, ".claude", "settings.json")
	}
	bin, err := os.Executable()
	if err == nil {
		bin, err = filepath.EvalSymlinks(bin)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	do := hooksetup.Install
	if args[0] == "uninstall" {
		do = hooksetup.Uninstall
	}
	res, err := do(*settings, hooksetup.Command(bin))
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	switch {
	case !res.Changed:
		fmt.Printf("%s: already up to date\n", *settings)
	case res.Backup != "":
		fmt.Printf("%s: updated (backup: %s)\n", *settings, res.Backup)
	default:
		fmt.Printf("%s: written\n", *settings)
	}
	return 0
}

// runDev serves on a loopback address only, with every request coming from one device.
func runDev(ctx context.Context, cfg server.Config, addr, device string) error {
	h, _, err := net.SplitHostPort(addr)
	if err != nil {
		return fmt.Errorf("--dev-listen: %w", err)
	}
	if ip := net.ParseIP(h); h != "localhost" && (ip == nil || !ip.IsLoopback()) {
		return fmt.Errorf("--dev-listen must be a loopback address, got %q", addr)
	}
	if device == "" {
		return errors.New("--dev-device is required with --dev-listen")
	}
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return err
	}
	if tcp, ok := ln.Addr().(*net.TCPAddr); !ok || !tcp.IP.IsLoopback() {
		ln.Close()
		return fmt.Errorf("--dev-listen resolved to a non-loopback address %s", ln.Addr())
	}
	cfg.Resolver = caller.Static{Name: device}
	log.Printf("dev mode: http://%s (every request is %q)", ln.Addr(), device)
	return serve(ctx, ln, server.New(cfg))
}

// runTailnet joins the tailnet as its own device and serves HTTPS on it.
func runTailnet(ctx context.Context, cfg server.Config, stateDir, hostname string) error {
	if err := checkStateDir(stateDir); err != nil {
		return err
	}
	if err := os.MkdirAll(stateDir, 0o700); err != nil {
		return err
	}
	ts := &tsnet.Server{
		Dir:      stateDir,
		Hostname: hostname,
		AuthKey:  os.Getenv("TS_AUTHKEY"), // first login only; otherwise approve the URL printed in the log
		UserLogf: log.Printf,
		Logf:     func(string, ...any) {},
	}
	defer ts.Close()
	st, err := ts.Up(ctx)
	if err != nil {
		return fmt.Errorf("join the tailnet: %w", err)
	}
	lc, err := ts.LocalClient()
	if err != nil {
		return err
	}
	cfg.Resolver = caller.WhoIs{Client: lc}
	ln, err := ts.ListenTLS("tcp", ":443")
	if err != nil {
		return fmt.Errorf("listen on the tailnet: %w", err)
	}
	name := hostname
	if st != nil && st.Self != nil {
		name = strings.TrimSuffix(st.Self.DNSName, ".")
	}
	cfg.Sessions.SetURL("https://" + name)
	log.Printf("serving https://%s (allowed: %s)", name, strings.Join(cfg.Allow, ", "))
	return serve(ctx, ln, server.New(cfg))
}

// checkStateDir refuses a missing or temporary state folder: losing it would drop `console` off the
// tailnet and need a new login.
func checkStateDir(dir string) error {
	if dir == "" {
		return errors.New("--state-dir is required: a persistent folder for the tsnet node (e.g. ~/Library/Application Support/Console/tsnet)")
	}
	abs, err := filepath.Abs(dir)
	if err != nil {
		return err
	}
	if r, err := filepath.EvalSymlinks(filepath.Dir(abs)); err == nil {
		abs = filepath.Join(r, filepath.Base(abs))
	}
	tmps := []string{os.TempDir(), "/tmp", "/private/tmp", "/var/folders", "/private/var/folders"}
	for _, t := range tmps {
		if r, err := filepath.EvalSymlinks(t); err == nil {
			t = r
		}
		t = filepath.Clean(t)
		if abs == t || strings.HasPrefix(abs, t+string(filepath.Separator)) {
			return fmt.Errorf("--state-dir %q is in a temporary folder; use a persistent one", dir)
		}
	}
	return nil
}

func serve(ctx context.Context, ln net.Listener, h http.Handler) error {
	base, cancel := context.WithCancel(context.Background())
	defer cancel()
	srv := &http.Server{
		Handler:           h,
		ReadHeaderTimeout: 10 * time.Second,
		BaseContext:       func(net.Listener) context.Context { return base },
	}
	errc := make(chan error, 1)
	go func() { errc <- srv.Serve(ln) }()
	select {
	case err := <-errc:
		return err
	case <-ctx.Done():
	}
	log.Print("shutting down")
	cancel() // ends the live streams so Shutdown does not wait on them
	sctx, scancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer scancel()
	return srv.Shutdown(sctx)
}

func splitList(s string) []string {
	var out []string
	for _, p := range strings.Split(s, ",") {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}
