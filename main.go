// ScreenShare: share your screen with friends in the browser, with
// viewers' pointers drawn on your real screen and optional remote control.
//
// One binary, two modes:
//
//	screenshare            tray app: runs the local helper and opens the site
//	                       (the one in screenshare.json, or a local server);
//	                       with Modo Servidor on it also hosts the site and
//	                       the TURN relay, like -server
//	screenshare -server    the site itself: page + rooms + signaling (Docker)
package main

import (
	"context"
	"crypto/rand"
	"embed"
	"encoding/hex"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"log"
	"net"
	"net/url"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"screenshare/helper"
	"screenshare/server"
	"screenshare/tray"
)

const version = "0.4.2"

//go:embed web
var webFiles embed.FS

// defaultSite is opened when screenshare.json names no site; localSite, as
// the site, means one served from this computer.
const (
	defaultSite = "https://screenshare.viniciusrodrigues.dev.br"
	localSite   = "local"
)

// fileConfig is screenshare.json next to the executable.
type fileConfig struct {
	// The hosted site, e.g. "https://tela.example.com". Empty: defaultSite.
	// "local": a local server on LocalPort serves it from this computer.
	Site      string `json:"site"`
	LocalPort int    `json:"localPort"`
	// Modo Servidor, the tray checkbox: saved on each click.
	ServerMode bool           `json:"serverMode"`
	Server     serverSettings `json:"server"`
}

// serverSettings of Modo Servidor: the -server env vars (see README), as
// JSON. An empty field falls back to its env var, then to the default.
type serverSettings struct {
	Addr           string `json:"addr"`
	TurnPublicIP   string `json:"turnPublicIP"`
	TurnSecret     string `json:"turnSecret"`
	TurnPort       string `json:"turnPort"`
	TurnRelayPorts string `json:"turnRelayPorts"`
	TurnRelayBind  string `json:"turnRelayBind"`
	TurnAllowPeers string `json:"turnAllowPeers"`
	TurnRealm      string `json:"turnRealm"`
	TurnURLs       string `json:"turnURLs"`
}

func (s serverSettings) get(key string) string {
	v := map[string]string{
		"ADDR": s.Addr, "TURN_PUBLIC_IP": s.TurnPublicIP, "TURN_SECRET": s.TurnSecret,
		"TURN_PORT": s.TurnPort, "TURN_RELAY_PORTS": s.TurnRelayPorts, "TURN_RELAY_BIND": s.TurnRelayBind,
		"TURN_ALLOW_PEERS": s.TurnAllowPeers, "TURN_REALM": s.TurnRealm, "TURN_URLS": s.TurnURLs,
	}[key]
	if v = strings.TrimSpace(v); v != "" {
		return v
	}
	return strings.TrimSpace(os.Getenv(key))
}

func main() {
	serverMode := flag.Bool("server", false, "run the site (page + rooms + signaling) instead of the tray app")
	addr := flag.String("addr", envOr("ADDR", ":8080"), "listen address in -server mode (env ADDR)")
	dryRun := flag.Bool("control-dry-run", false, "print remote-control input instead of performing it")
	noBrowser := flag.Bool("no-browser", false, "don't open the browser on start")
	flag.Parse()

	web, _ := fs.Sub(webFiles, "web")
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()

	if *serverMode {
		get := func(key string) string {
			if key == "ADDR" {
				return *addr
			}
			return strings.TrimSpace(os.Getenv(key))
		}
		if err := runServer(ctx, web, get); err != nil {
			log.Fatal(err)
		}
		return
	}

	exeDir := "."
	if exe, err := os.Executable(); err == nil {
		exeDir = filepath.Dir(exe)
	}
	setupLog(exeDir)
	fc, _ := loadConfig(exeDir)
	log.Printf("ScreenShare %s", version)

	st := &helper.Status{}
	ctx, cancel := context.WithCancel(ctx)
	srv := &serverCtl{ctx: ctx, web: web}
	srv.setStatus("Servidor: desligado")
	sites := &siteCtl{ctx: ctx, web: web}
	sites.set(fc.Site, fc.LocalPort)
	var saveMu sync.Mutex
	tray.Run(tray.Options{
		SiteURL: sites.get,
		OnChangeSite: func() {
			saveMu.Lock()
			cur, err := loadConfig(exeDir)
			saveMu.Unlock()
			if err != nil {
				tray.PromptText("ScreenShare", "O screenshare.json tem um erro e não pode ser salvo. Corrija o arquivo e tente de novo.", err.Error(), "")
				return
			}
			label := fmt.Sprintf("URL do site, por exemplo https://tela.seudominio.com\nVazio: site padrão. \"local\": neste PC (http://localhost:%d).", or0(cur.LocalPort, 8090))
			value, errText := or(cur.Site, defaultSite), ""
			for {
				v, ok := tray.PromptText("ScreenShare – URL do site", label, value, errText)
				if !ok {
					return
				}
				site, err := cleanSite(v)
				if err == nil {
					value = site
					break
				}
				value, errText = v, err.Error()
			}
			saveMu.Lock()
			if cur, err = loadConfig(exeDir); err == nil {
				cur.Site = value
				err = saveConfig(exeDir, cur)
			}
			saveMu.Unlock()
			if err != nil {
				log.Printf("screenshare.json: not saved: %v", err)
				return
			}
			sites.set(cur.Site, cur.LocalPort)
		},
		Status:       st,
		ServerMode:   fc.ServerMode,
		ServerStatus: srv.getStatus,
		OnServerMode: func(on bool) {
			// Re-read the file, so edits to "server" apply on the next click.
			saveMu.Lock()
			cur, err := loadConfig(exeDir)
			if err == nil {
				cur.ServerMode = on
				err = saveConfig(exeDir, cur)
			}
			saveMu.Unlock()
			if err != nil {
				log.Printf("screenshare.json: not saved: %v", err)
			}
			srv.set(on, cur.Server)
		},
		OnReady: func() {
			if fc.ServerMode {
				srv.set(true, fc.Server)
			}
			go func() {
				more := func() []string { return []string{sites.get()} }
				err := helper.Run(ctx, helper.Options{Version: version, MoreOrigins: more, DryRun: *dryRun}, st)
				if err != nil {
					log.Printf("%v", err)
				}
			}()
			if !*noBrowser {
				time.Sleep(300 * time.Millisecond)
				tray.OpenBrowser(sites.get())
			}
		},
		OnQuit: cancel,
	})
}

// loadConfig reads screenshare.json. The error is a file that doesn't
// parse: saving over it would lose what the user wrote.
func loadConfig(dir string) (fileConfig, error) {
	var fc fileConfig
	b, err := os.ReadFile(filepath.Join(dir, "screenshare.json"))
	if err != nil {
		// First run: leave a template to fill in.
		tmpl := fileConfig{Site: defaultSite, LocalPort: 8090, Server: serverSettings{Addr: ":8080"}}
		saveConfig(dir, tmpl)
		return tmpl, nil
	}
	if err := json.Unmarshal(b, &fc); err != nil {
		log.Printf("screenshare.json: %v", err)
		return fc, err
	}
	return fc, nil
}

func saveConfig(dir string, fc fileConfig) error {
	b, _ := json.MarshalIndent(fc, "", "  ")
	return os.WriteFile(filepath.Join(dir, "screenshare.json"), append(b, '\n'), 0o644)
}

// cleanSite checks a site typed in the tray dialog and keeps only its
// origin, which is what the helper compares. Empty (the default site) and
// "local" are kept as they are.
func cleanSite(v string) (string, error) {
	v = strings.TrimSpace(v)
	if v == "" {
		return "", nil
	}
	if strings.EqualFold(v, localSite) {
		return localSite, nil
	}
	if !strings.Contains(v, "://") {
		v = "https://" + v
	}
	u, err := url.Parse(v)
	if err != nil || u.Hostname() == "" || strings.ContainsAny(u.Host, " \t") {
		return "", fmt.Errorf("URL inválida")
	}
	if u.Scheme != "https" && u.Scheme != "http" {
		return "", fmt.Errorf("use https:// ou http://")
	}
	return u.Scheme + "://" + strings.ToLower(u.Host), nil
}

func or0(v, def int) int {
	if v != 0 {
		return v
	}
	return def
}

// siteCtl is the site the tray opens and the helper trusts. For
// "local" it also runs that site on localhost.
type siteCtl struct {
	ctx    context.Context
	web    fs.FS
	mu     sync.Mutex
	url    atomic.Value // string
	cancel context.CancelFunc
	done   chan struct{}
}

func (c *siteCtl) get() string { return c.url.Load().(string) }

func (c *siteCtl) set(site string, localPort int) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.cancel != nil {
		c.cancel()
		<-c.done
		c.cancel = nil
	}
	site = or(strings.TrimRight(strings.TrimSpace(site), "/"), defaultSite)
	if strings.EqualFold(site, localSite) {
		addr := fmt.Sprintf("127.0.0.1:%d", or0(localPort, 8090))
		site = "http://localhost:" + addr[strings.LastIndex(addr, ":")+1:]
		ctx, cancel := context.WithCancel(c.ctx)
		done := make(chan struct{})
		c.cancel, c.done = cancel, done
		go func() {
			defer close(done)
			if err := server.Run(ctx, server.Config{Addr: addr, Web: c.web}); err != nil {
				log.Printf("local server: %v", err)
			}
		}()
	}
	c.url.Store(site)
	log.Printf("site: %s", site)
}

// serverCtl starts and stops Modo Servidor from the tray.
type serverCtl struct {
	ctx    context.Context
	web    fs.FS
	mu     sync.Mutex
	cancel context.CancelFunc
	done   chan struct{}
	status atomic.Value // string
}

func (c *serverCtl) setStatus(s string) { c.status.Store(s) }
func (c *serverCtl) getStatus() string  { return c.status.Load().(string) }

// set stops the running server, if any, and starts it again when on.
func (c *serverCtl) set(on bool, s serverSettings) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.cancel != nil {
		c.cancel()
		<-c.done // ports free before starting again
		c.cancel = nil
	}
	if !on {
		log.Printf("Modo Servidor: off")
		c.setStatus("Servidor: desligado")
		return
	}
	ctx, cancel := context.WithCancel(c.ctx)
	done := make(chan struct{})
	c.cancel, c.done = cancel, done
	addr := or(s.get("ADDR"), ":8080")
	turn := "com TURN"
	if s.get("TURN_PUBLIC_IP") == "" {
		turn = "sem TURN"
	}
	c.setStatus(fmt.Sprintf("Servidor: ligado em %s (%s)", addr, turn))
	go func() {
		defer close(done)
		if err := runServer(ctx, c.web, s.get); err != nil && ctx.Err() == nil {
			log.Printf("Modo Servidor: %v", err)
			c.setStatus("Servidor: erro – " + err.Error())
		}
	}()
}

// The tray build has no console: log to screenshare.log next to the exe.
func setupLog(dir string) {
	f, err := os.OpenFile(filepath.Join(dir, "screenshare.log"), os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
	if err != nil {
		return
	}
	log.SetOutput(io.MultiWriter(f, os.Stderr))
}

func envOr(key, def string) string {
	return or(strings.TrimSpace(os.Getenv(key)), def)
}

func or(v, def string) string {
	if v != "" {
		return v
	}
	return def
}

func splitList(s string) []string {
	var out []string
	for _, v := range strings.Split(s, ",") {
		if v = strings.TrimSpace(v); v != "" {
			out = append(out, v)
		}
	}
	return out
}

// runServer is -server mode and Modo Servidor: the site, plus the built-in
// TURN relay when TURN_PUBLIC_IP is set. get reads a setting by its env var
// name. It returns once both have stopped: when ctx ends, or the first error.
func runServer(ctx context.Context, web fs.FS, get func(string) string) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	cfg := server.Config{Addr: or(get("ADDR"), ":8080"), Web: web, TurnSecret: get("TURN_SECRET"), TurnURLs: splitList(get("TURN_URLS"))}
	errc := make(chan error, 2)
	running := 1
	if public := get("TURN_PUBLIC_IP"); public != "" {
		tc, err := turnConfig(public, cfg.TurnSecret, get)
		if err != nil {
			return err
		}
		cfg.TurnSecret = tc.Secret
		if len(cfg.TurnURLs) == 0 {
			cfg.TurnURLs = tc.URLs()
		}
		running++
		go func() { errc <- server.RunTURN(ctx, tc) }()
	}
	log.Printf("ScreenShare %s server (TURN: %s)", version, strings.Join(cfg.TurnURLs, ", "))
	go func() { errc <- server.Run(ctx, cfg) }()
	err := <-errc
	cancel()
	for ; running > 1; running-- {
		if e := <-errc; err == nil {
			err = e
		}
	}
	return err
}

func turnConfig(public, secret string, get func(string) string) (server.TurnConfig, error) {
	tc := server.TurnConfig{Realm: or(get("TURN_REALM"), "screenshare"), Secret: secret, RelayBind: get("TURN_RELAY_BIND")}
	ip := net.ParseIP(public)
	if ip == nil {
		ips, err := net.LookupIP(public)
		if err != nil || len(ips) == 0 {
			return tc, fmt.Errorf("TURN_PUBLIC_IP: can't resolve %q", public)
		}
		ip = ips[0]
	}
	tc.PublicIP = ip
	port, err := strconv.Atoi(or(get("TURN_PORT"), "3478"))
	if err != nil || port < 1 || port > 65535 {
		return tc, fmt.Errorf("TURN_PORT: invalid")
	}
	tc.Port = port
	lo, hi, ok := strings.Cut(or(get("TURN_RELAY_PORTS"), "49152-65535"), "-")
	min, err1 := strconv.Atoi(strings.TrimSpace(lo))
	max, err2 := strconv.Atoi(strings.TrimSpace(hi))
	if !ok || err1 != nil || err2 != nil || min < 1024 || max > 65535 || min > max {
		return tc, fmt.Errorf("TURN_RELAY_PORTS: want e.g. 49152-65535")
	}
	tc.MinPort, tc.MaxPort = uint16(min), uint16(max)
	if tc.AllowPeers, err = server.ParseCIDRs(splitList(get("TURN_ALLOW_PEERS"))); err != nil {
		return tc, fmt.Errorf("TURN_ALLOW_PEERS: %w", err)
	}
	if tc.Secret == "" {
		// Only this server hands out credentials, so a fresh one per start works.
		b := make([]byte, 32)
		rand.Read(b)
		tc.Secret = hex.EncodeToString(b)
		log.Printf("turn: TURN_SECRET not set, using a random one (other apps can't share this relay)")
	}
	return tc, nil
}
