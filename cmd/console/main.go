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
	"context"
	"errors"
	"flag"
	"fmt"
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
	"github.com/darukristian16/mac-remote-dev/internal/hostprog"
	"github.com/darukristian16/mac-remote-dev/internal/projects"
	"github.com/darukristian16/mac-remote-dev/internal/remote"
	"github.com/darukristian16/mac-remote-dev/internal/server"
	"github.com/darukristian16/mac-remote-dev/web"
)

var version = "dev" // set with -ldflags "-X main.version=..."

func main() {
	var (
		stateDir  = flag.String("state-dir", "", "persistent folder for the tsnet node's state (required unless --dev-listen); never a temp folder")
		hostname  = flag.String("hostname", "console", "the Console's device name on the tailnet")
		allow     = flag.String("allow", "", "comma-separated tailnet machine names that may use the Console (the Laptop and the Phone)")
		binDir    = flag.String("bin-dir", "", "run external programs (docker, tmux, claude, launchctl, tailscale, git) from this folder instead of the Host's")
		devListen = flag.String("dev-listen", "", "skip tsnet and listen on this loopback address (development and tests only)")
		devDevice = flag.String("dev-device", "", "with --dev-listen: the device every request comes from")
		heartbeat = flag.Duration("heartbeat", 15*time.Second, "interval of the live stream's ping")
		confPath  = flag.String("config", "", "the central Console config file (default: config.json next to --state-dir; required with --dev-listen)")
		homeDir   = flag.String("home", "", "the owner's home folder, ~ (default: the current user's; tests only)")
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
	cfg.Projects, err = openProjects(*confPath, *stateDir, *homeDir, *devListen != "")
	if err != nil {
		log.Fatal(err)
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	// launchd gives the Console no locale. tmux then prints tabs and non-ASCII as "_", and the
	// windows the Console starts (and the Claude sessions in them) would not be UTF-8. The owner's
	// terminal sets one; set the character type the same way, without choosing a language.
	if os.Getenv("LC_ALL") == "" && os.Getenv("LC_CTYPE") == "" && os.Getenv("LANG") == "" {
		os.Setenv("LC_CTYPE", "UTF-8")
	}

	// Remote Control servers run in tmux windows that outlive the Console; a restarted Console
	// takes over the ones still running.
	cfg.Hub = server.NewHub()
	rc := remote.New(remote.Options{Programs: progs, Home: cfg.Projects.Home(), OnChange: func() { cfg.Hub.Notify("projects") }})
	cfg.Projects.SetRemote(rc)
	go rc.Run(ctx)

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

// openProjects opens the central config and the Projects list. The config defaults to the folder
// that holds the tsnet state (~/Library/Application Support/Console/config.json), and never lives
// in the folder of discovered repos.
func openProjects(confPath, stateDir, home string, dev bool) (*projects.Service, error) {
	if confPath == "" {
		if dev {
			return nil, errors.New("--config is required with --dev-listen: the Console config file (e.g. .dev/config.json)")
		}
		if stateDir == "" {
			return nil, checkStateDir(stateDir)
		}
		abs, err := filepath.Abs(stateDir)
		if err != nil {
			return nil, err
		}
		confPath = filepath.Join(filepath.Dir(abs), "config.json")
	}
	confPath, err := filepath.Abs(confPath)
	if err != nil {
		return nil, err
	}
	if home == "" {
		if home, err = os.UserHomeDir(); err != nil {
			return nil, err
		}
	}
	store := config.Open(confPath)
	svc, err := projects.New(home, store)
	if err != nil {
		return nil, err
	}
	if svc.InProjectsDir(confPath) {
		return nil, fmt.Errorf("--config %s is inside %s; keep the Console config outside every Project", confPath, svc.Dir())
	}
	if _, err := store.Get(); err != nil {
		log.Printf("warning: %v", err)
	}
	log.Printf("config: %s", confPath)
	return svc, nil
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
