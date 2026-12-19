// Command torrentruler is the web application (TorrentRuler.Web's Program.cs).
package main

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/jgarza9788/torrentruler/internal/dataprotect"
	"github.com/jgarza9788/torrentruler/internal/engine"
	"github.com/jgarza9788/torrentruler/internal/logx"
	"github.com/jgarza9788/torrentruler/internal/store"
	"github.com/jgarza9788/torrentruler/internal/web"
)

var lifetime = logx.Get("Microsoft.Hosting.Lifetime")

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "Unhandled exception. "+logx.ExceptionString(err))
		os.Exit(134)
	}
}

// config is the subset of the host configuration Program.cs depends on: command-line
// "--key value"/"--key=value"/"key=value", then ASPNETCORE_*, then DOTNET_* environment variables.
func config(key string) (string, bool) {
	args := os.Args[1:]
	val, found := "", false
	for i := 0; i < len(args); i++ {
		a := args[i]
		k := a
		hasDash := false
		switch {
		case strings.HasPrefix(a, "--"):
			k, hasDash = a[2:], true
		case strings.HasPrefix(a, "/"):
			k, hasDash = a[1:], true
		}
		if eq := strings.IndexByte(k, '='); eq >= 0 {
			if strings.EqualFold(k[:eq], key) {
				val, found = k[eq+1:], true
			}
			continue
		}
		if hasDash && i+1 < len(args) {
			if strings.EqualFold(k, key) {
				val, found = args[i+1], true
			}
			i++
		}
	}
	if found {
		return val, true
	}
	if v, ok := os.LookupEnv("ASPNETCORE_" + strings.ToUpper(key)); ok {
		return v, true
	}
	if v, ok := os.LookupEnv("DOTNET_" + strings.ToUpper(key)); ok {
		return v, true
	}
	return "", false
}

func run() error {
	contentRoot, err := os.Getwd()
	if err != nil {
		return err
	}
	if v, ok := config("contentRoot"); ok && v != "" {
		contentRoot, _ = filepath.Abs(v)
	}
	envName := "Production"
	if v, ok := config("environment"); ok && v != "" {
		envName = v
	}

	dataDir, ok := os.LookupEnv("TORRENTRULER_DATA_DIR")
	if !ok {
		dataDir = filepath.Join(contentRoot, "data")
	}
	if err := os.MkdirAll(dataDir, 0o755); err != nil {
		return err
	}
	logDir, ok := os.LookupEnv("TORRENTRULER_LOG_DIR")
	if !ok {
		logDir = filepath.Join(contentRoot, "log")
	}
	dbPath := filepath.Join(dataDir, "torrentruler.db")

	levelName, ok := os.LookupEnv("TORRENTRULER_LOG_LEVEL")
	if !ok {
		levelName = store.ReadPersistedLogLevelName(dbPath)
	}
	includeFile := !strings.EqualFold(envName, "Testing")
	if err := logx.Configure(logDir, logx.MapLevel(&levelName), includeFile); err != nil {
		return err
	}

	st, err := store.Open(dbPath)
	if err != nil {
		return err
	}
	defer st.Close()
	dp := dataprotect.New(filepath.Join(dataDir, "keys"))
	svc := web.NewServices(st, dp)

	if err := st.Migrate(context.Background()); err != nil {
		return err
	}

	srv, err := web.NewServer(st, dp, svc)
	if err != nil {
		return err
	}
	srv.Development = strings.EqualFold(envName, "Development")
	srv.EnvironmentName = envName

	addrs, err := listenAddresses()
	if err != nil {
		return err
	}

	// DataProtectionHostedService: load (or create) the key ring at startup.
	if err := dp.EnsureKey(); err != nil {
		logx.Get("Microsoft.AspNetCore.DataProtection.Internal.DataProtectionHostedService").
			Error(err, "An error occurred while reading the key ring.")
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	scheduler := engine.NewRuleScheduler(st, svc.Gate, func() interface {
		Run(ctx context.Context, ruleID int) error
	} {
		return svc.NewRunner()
	})
	var bg sync.WaitGroup
	bg.Add(1)
	go func() { defer bg.Done(); scheduler.Run(ctx) }()

	// GenericWebHostService.StartAsync: URLS wins over HTTP_PORTS / HTTPS_PORTS, with a warning
	// (the official images set ASPNETCORE_HTTP_PORTS=8080, and the Dockerfile sets URLS too).
	if urls, _ := config("urls"); urls != "" {
		httpPorts, _ := config("http_ports")
		httpsPorts, _ := config("https_ports")
		if httpPorts != "" || httpsPorts != "" {
			logx.Get("Microsoft.AspNetCore.Hosting.Diagnostics").Warn(nil,
				"Overriding HTTP_PORTS '{http}' and HTTPS_PORTS '{https}'. Binding to values defined by URLS instead '{urls}'.",
				httpPorts, httpsPorts, urls)
		}
	}
	hs := &http.Server{Handler: srv, ReadHeaderTimeout: 30 * time.Second}
	var listeners []net.Listener
	for _, a := range addrs {
		for _, hp := range a.binds {
			l, err := net.Listen("tcp", hp)
			if err != nil && strings.HasPrefix(hp, "[::1]:") && len(a.binds) > 1 {
				continue // Kestrel tolerates a missing IPv6 loopback for "localhost"
			}
			if err != nil {
				for _, l := range listeners {
					l.Close()
				}
				stop()
				bg.Wait()
				if errors.Is(err, syscall.EADDRINUSE) {
					return fmt.Errorf("Failed to bind to address %s: address already in use.", a.display)
				}
				return err
			}
			listeners = append(listeners, l)
		}
	}
	serveErr := make(chan error, len(listeners))
	for _, l := range listeners {
		go func(l net.Listener) { serveErr <- hs.Serve(l) }(l)
	}
	for _, a := range addrs {
		lifetime.Info("Now listening on: {address}", a.display)
	}
	lifetime.Info("Application started. Press Ctrl+C to shut down.")
	lifetime.Info("Hosting environment: {EnvName}", envName)
	lifetime.Info("Content root path: {ContentRoot}", contentRoot)

	select {
	case <-ctx.Done():
	case err := <-serveErr:
		if !errors.Is(err, http.ErrServerClosed) {
			stop()
			bg.Wait()
			return err
		}
	}
	lifetime.Info("Application is shutting down...")
	stop()
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	hs.Shutdown(shutdownCtx)
	bg.Wait()
	return nil
}

type listenAddr struct {
	display string
	binds   []string
}

// listenAddresses is Kestrel's address resolution: "urls" (semicolon-separated), else
// "http_ports", else http://localhost:5000. Only http:// is supported.
func listenAddresses() ([]listenAddr, error) {
	var urls []string
	if v, ok := config("urls"); ok && strings.TrimSpace(v) != "" {
		urls = splitList(v)
	} else if v, ok := config("http_ports"); ok && strings.TrimSpace(v) != "" {
		for _, p := range splitList(v) {
			urls = append(urls, "http://*:"+p)
		}
	}
	if len(urls) == 0 {
		urls = []string{"http://localhost:5000"}
	}
	var out []listenAddr
	for _, u := range urls {
		a, err := parseURL(u)
		if err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, nil
}

func splitList(v string) []string {
	var out []string
	for _, s := range strings.Split(v, ";") {
		if s = strings.TrimSpace(s); s != "" {
			out = append(out, s)
		}
	}
	return out
}

func parseURL(u string) (listenAddr, error) {
	const scheme = "http://"
	if !strings.HasPrefix(strings.ToLower(u), scheme) {
		if strings.HasPrefix(strings.ToLower(u), "https://") {
			return listenAddr{}, fmt.Errorf("HTTPS endpoints are not supported: '%s'", u)
		}
		return listenAddr{}, fmt.Errorf("Unrecognized scheme in server address '%s'. Only 'http://' is supported.", u)
	}
	rest := u[len(scheme):]
	if i := strings.IndexByte(rest, '/'); i >= 0 {
		if rest[i:] != "/" {
			return listenAddr{}, fmt.Errorf("A path base can only be configured using IApplicationBuilder.UsePathBase().")
		}
		rest = rest[:i]
	}
	host, port := rest, "80"
	if strings.HasPrefix(host, "[") {
		end := strings.IndexByte(host, ']')
		if end < 0 {
			return listenAddr{}, fmt.Errorf("Invalid url: '%s'", u)
		}
		if end+1 < len(host) && host[end+1] == ':' {
			port = host[end+2:]
		}
		host = host[:end+1]
	} else if i := strings.LastIndexByte(host, ':'); i >= 0 {
		host, port = host[:i], host[i+1:]
	}
	if _, err := strconv.ParseUint(port, 10, 16); err != nil {
		return listenAddr{}, fmt.Errorf("Invalid url: '%s'", u)
	}
	switch {
	case host == "*" || host == "+" || host == "" || host == "0.0.0.0" || host == "[::]":
		return listenAddr{display: "http://[::]:" + port, binds: []string{":" + port}}, nil
	case strings.EqualFold(host, "localhost"):
		return listenAddr{display: "http://localhost:" + port, binds: []string{"127.0.0.1:" + port, "[::1]:" + port}}, nil
	}
	h := strings.Trim(host, "[]")
	ip := net.ParseIP(h)
	if ip == nil {
		// A host name binds to any IP address (Kestrel warns and listens on all interfaces).
		return listenAddr{display: "http://[::]:" + port, binds: []string{":" + port}}, nil
	}
	return listenAddr{display: "http://" + host + ":" + port, binds: []string{net.JoinHostPort(h, port)}}, nil
}
