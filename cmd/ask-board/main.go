package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"slices"
	"syscall"
	"time"

	"ask-board/internal/cli"
	"ask-board/internal/deliver"
	"ask-board/internal/idle"
	"ask-board/internal/inbox"
	"ask-board/internal/install"
	"ask-board/internal/key"
	"ask-board/internal/mcp"
	"ask-board/internal/push"
	"ask-board/internal/server"
	"ask-board/internal/settings"
	"ask-board/internal/socket"
)

const (
	ioregPath   = "/usr/sbin/ioreg"
	sysctlPath  = "/usr/sbin/sysctl"
	backendAddr = "127.0.0.1:8721"
)

func main() {
	if len(os.Args) > 1 {
		switch os.Args[1] {
		case "serve":
			os.Exit(serve(os.Args[2:]))
		case "mcp":
			os.Exit(runMCP(os.Args[2:]))
		case "key":
			os.Exit(cli.Main(os.Args[1:], os.Stdout, os.Stderr))
		case "setup":
			os.Exit(runSetup(os.Args[2:]))
		}
	}
	fmt.Fprintln(os.Stderr, "usage: ask-board serve|mcp|setup|key [arguments]")
	os.Exit(2)
}

func runMCP(args []string) int {
	fs := flag.NewFlagSet("mcp", flag.ContinueOnError)
	fs.Usage = func() {
		fmt.Fprintln(os.Stderr, "usage: ask-board mcp --data DIR")
	}
	data := fs.String("data", "", "")
	if fs.Parse(args) != nil {
		return 2
	}
	if fs.NArg() > 0 || *data == "" {
		fs.Usage()
		return 2
	}
	conf, err := settings.Load(filepath.Join(*data, "settings.json"))
	if err != nil {
		fmt.Fprintf(os.Stderr, "ask-board: mcp: %v\n", err)
		return 1
	}
	dir, _ := os.Getwd()
	err = mcp.Serve(context.Background(), os.Stdin, os.Stdout, mcp.Config{
		Socket:  socket.Path(*data),
		KeyPath: filepath.Join(*data, "key"),
		PageURL: "https://" + conf.TailscaleHost + "/",
		Getenv:  os.Getenv,
		Dir:     dir,
	})
	if err != nil {
		fmt.Fprintf(os.Stderr, "ask-board: mcp: %v\n", err)
		return 1
	}
	return 0
}

func runSetup(args []string) int {
	if len(args) > 0 {
		fmt.Fprintln(os.Stderr, "usage: ask-board setup (run it from the ask-board repo folder)")
		return 2
	}
	home, err := os.UserHomeDir()
	var repo string
	if err == nil {
		repo, err = os.Getwd()
	}
	if err == nil {
		data := filepath.Join(home, "Library", "Application Support", "ask-board")
		agents := filepath.Join(home, "Library", "LaunchAgents")
		err = install.Setup(install.Config{
			Repo:            repo,
			Binary:          filepath.Join(home, ".local", "bin", "ask-board"),
			KeyPath:         filepath.Join(data, "key"),
			Label:           "local.ask-board",
			HelperLabel:     "local.ask-board.alerts",
			PlistPath:       filepath.Join(agents, "local.ask-board.plist"),
			HelperPlistPath: filepath.Join(agents, "local.ask-board.alerts.plist"),
			LogPath:         filepath.Join(home, "Library", "Logs", "ask-board.log"),
			HelperApp:       filepath.Join(home, "Applications", "Ask Board.app"),
			TailscaleCandidates: []string{
				lookPath("tailscale"),
				"/usr/local/bin/tailscale",
				"/opt/homebrew/bin/tailscale",
				"/Applications/Tailscale.app/Contents/MacOS/Tailscale",
			},
			T3Candidates: []string{
				os.Getenv("T3CODE_CLI_PATH"),
				lookPath("t3"),
				filepath.Join(home, ".local", "bin", "t3"),
				filepath.Join(home, ".t3", "bin", "t3"),
			},
			GoPath:        "go",
			SwiftcPath:    "/usr/bin/swiftc",
			SipsPath:      "/usr/bin/sips",
			CodesignPath:  "/usr/bin/codesign",
			IDPath:        "/usr/bin/id",
			LaunchctlPath: "/bin/launchctl",
			HTTPSPort:     8445,
			Socket:        socket.Path(data),
			BackendAddr:   backendAddr,
			UID:           os.Getuid(),
			ReloadWait:    15 * time.Second,
			StartWait:     20 * time.Second,
		}, os.Stdout)
	}
	if err != nil {
		fmt.Fprintf(os.Stderr, "ask-board: setup: %v\n", err)
		return 1
	}
	return 0
}

// lookPath drops a relative match (exec.ErrDot): launch agents need absolute paths.
func lookPath(name string) string {
	path, err := exec.LookPath(name)
	if err != nil {
		return ""
	}
	return path
}

func serve(args []string) int {
	home, err := os.UserHomeDir()
	if err != nil {
		log.Printf("serve: %v", err)
		return 1
	}
	fs := flag.NewFlagSet("serve", flag.ContinueOnError)
	fs.Usage = func() {
		fmt.Fprintln(os.Stderr, "usage: ask-board serve [--state PATH] [--tailscale ADDR] [--alerts=false]")
	}
	statePath := fs.String("state", filepath.Join(home, "Library", "Application Support", "ask-board", "state.json"), "")
	tailscale := fs.String("tailscale", backendAddr, "")
	alerts := fs.Bool("alerts", true, "")
	if fs.Parse(args) != nil {
		return 2
	}
	if fs.NArg() > 0 {
		fs.Usage()
		return 2
	}
	if !isLoopback(*tailscale) {
		fmt.Fprintln(os.Stderr, "ask-board: --tailscale takes 127.0.0.1:<port>")
		return 2
	}
	data := filepath.Dir(*statePath)
	conf, err := settings.Load(filepath.Join(data, "settings.json"))
	if err != nil {
		log.Printf("serve: %v", err)
		return 1
	}

	// A second serve must stop before it changes the state file or the socket file that the first one uses.
	release, err := lockState(*statePath)
	if err != nil {
		log.Printf("serve: %v", err)
		return 1
	}
	defer release()
	page, err := net.Listen("tcp", *tailscale)
	if err != nil {
		log.Printf("serve: %v", err)
		return 1
	}

	k, err := key.Ensure(filepath.Join(data, "key"))
	if err != nil {
		log.Printf("serve: %v", err)
		return 1
	}
	alertKey, err := shareThisMac(data, conf.TailscaleHost)
	if err != nil {
		log.Printf("another Mac may not be able to send its alerts here: %v", err)
	}
	in, err := inbox.Open(*statePath, time.Now())
	if err != nil {
		log.Printf("serve: %v", err)
		return 1
	}
	// The socket comes last: setup takes one that answers as a server that is ready and holds the page port,
	// and the owner can copy this-mac.json right after setup.
	sock, err := socket.Listen(socket.Path(data))
	if err != nil {
		log.Printf("serve: %v", err)
		return 1
	}

	c := server.Config{
		Key:           k,
		AlertKey:      alertKey,
		TailscaleHost: conf.TailscaleHost,
		AllowedLogin:  conf.Login,
		T3Path:        conf.T3Path,
		Idle:          func() (time.Duration, error) { return idle.Since(ioregPath, sysctlPath) },
		IdleAfter:     3 * time.Minute,
	}
	if other, err := settings.LoadMac(filepath.Join(data, "other-mac.json")); err == nil {
		c.OtherMac = server.NewOtherMac(other)
	} else if !errors.Is(err, os.ErrNotExist) {
		log.Printf("alerts go to no other Mac: %v", err)
	}
	if !*alerts {
		c.AlertsOff = "phone alerts are off: serve runs with --alerts=false"
	} else if sender, err := pushSender(filepath.Join(data, "push-key")); err != nil {
		c.AlertsOff = "phone alerts are off: " + err.Error()
	} else {
		c.Push, c.PushKey = sender, push.PublicKey(sender.Key)
	}
	if c.Push == nil {
		log.Print(c.AlertsOff)
	}
	srv := server.New(in, c)

	base, cancelBase := context.WithCancel(context.Background())
	defer cancelBase()
	signals, stopSignals := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stopSignals()

	go deliver.New(in, deliver.Config{
		T3Path: conf.T3Path, Owner: conf.OwnerName, RetryInterval: time.Minute, RetryWindow: 30 * time.Minute,
	}).Run(base)
	go prune(base, in)

	listeners := []net.Listener{page, sock}
	servers := []*http.Server{{Handler: srv.TailscaleHandler()}, {Handler: srv.LocalHandler()}}
	failed := make(chan error, len(servers))
	for i, h := range servers {
		h.BaseContext = func(net.Listener) context.Context { return base }
		h.ReadHeaderTimeout = 10 * time.Second
		go func() { failed <- h.Serve(listeners[i]) }()
	}
	log.Printf("serving on %s and %s (tailscale)", sock.Addr(), *tailscale)

	code := 0
	select {
	case <-signals.Done():
		log.Print("stopping")
	case err := <-failed:
		log.Printf("serve: %v", err)
		code = 1
	}
	// Canceled before Shutdown, so SSE streams end and Shutdown does not wait for them.
	cancelBase()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	clean := true
	// The socket closes first: with alert streams and T3 lookups canceled, a slow page visit must not keep it open.
	for _, h := range slices.Backward(servers) {
		if err := h.Shutdown(ctx); err != nil {
			log.Printf("shutdown: %v", err)
			clean = false
		}
	}
	if clean {
		srv.Wait()
	}
	log.Print("stopped")
	return code
}

// shareThisMac writes the file that the owner copies to another Mac, so that its alerts come here too.
func shareThisMac(data, host string) (alertKey string, err error) {
	alertKey, err = key.Ensure(filepath.Join(data, "alert-key"))
	if err == nil {
		err = settings.Save(filepath.Join(data, "this-mac.json"), settings.Mac{Address: "https://" + host, Key: alertKey})
	}
	return alertKey, err
}

func pushSender(keyPath string) (*push.Sender, error) {
	hexKey, err := key.Ensure(keyPath)
	if err != nil {
		return nil, err
	}
	signer, err := push.NewKey(hexKey)
	if err != nil {
		return nil, err
	}
	return &push.Sender{Key: signer, Client: &http.Client{Timeout: 10 * time.Second}}, nil
}

func lockState(statePath string) (release func(), err error) {
	dir := filepath.Dir(statePath)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(filepath.Join(dir, "state.lock"), os.O_RDWR|os.O_CREATE, 0o600)
	if err != nil {
		return nil, err
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		f.Close()
		if errors.Is(err, syscall.EWOULDBLOCK) {
			return nil, fmt.Errorf("another ask-board serve uses %s", statePath)
		}
		return nil, err
	}
	return func() { f.Close() }, nil
}

func isLoopback(addr string) bool {
	host, _, err := net.SplitHostPort(addr)
	return err == nil && host == "127.0.0.1"
}

func prune(ctx context.Context, in *inbox.Inbox) {
	t := time.NewTicker(time.Hour)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			if err := in.Prune(time.Now()); err != nil {
				log.Printf("prune: %v", err)
			}
		}
	}
}
