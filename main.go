// ScreenShare: share your screen with friends in the browser, with
// viewers' pointers drawn on your real screen and optional remote control.
//
// One binary, two modes:
//
//	screenshare            tray app: runs the local helper and opens the site
//	                       (the one in screenshare.json, or a local server)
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
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"screenshare/helper"
	"screenshare/server"
	"screenshare/tray"
)

const version = "0.1.0"

//go:embed web
var webFiles embed.FS

// fileConfig is screenshare.json next to the executable.
type fileConfig struct {
	// The hosted site, e.g. "https://tela.example.com". Empty: a local
	// server on LocalPort serves the site from this computer.
	Site      string `json:"site"`
	LocalPort int    `json:"localPort"`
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
		if err := runServer(ctx, web, *addr); err != nil {
			log.Fatal(err)
		}
		return
	}

	exeDir := "."
	if exe, err := os.Executable(); err == nil {
		exeDir = filepath.Dir(exe)
	}
	setupLog(exeDir)
	fc := loadConfig(exeDir)
	site := strings.TrimRight(fc.Site, "/")
	local := site == ""
	if local {
		if fc.LocalPort == 0 {
			fc.LocalPort = 8090
		}
		site = fmt.Sprintf("http://localhost:%d", fc.LocalPort)
	}
	log.Printf("ScreenShare %s – site %s", version, site)

	st := &helper.Status{}
	ctx, cancel := context.WithCancel(ctx)
	tray.Run(tray.Options{
		SiteURL: site,
		Status:  st,
		OnReady: func() {
			if local {
				go func() {
					cfg := server.Config{Addr: fmt.Sprintf("127.0.0.1:%d", fc.LocalPort), Web: web}
					if err := server.Run(ctx, cfg); err != nil {
						log.Printf("local server: %v", err)
					}
				}()
			}
			go func() {
				err := helper.Run(ctx, helper.Options{Version: version, Origins: []string{site}, DryRun: *dryRun}, st)
				if err != nil {
					log.Printf("%v", err)
				}
			}()
			if !*noBrowser {
				time.Sleep(300 * time.Millisecond)
				tray.OpenBrowser(site)
			}
		},
		OnQuit: cancel,
	})
}

func loadConfig(dir string) fileConfig {
	var fc fileConfig
	path := filepath.Join(dir, "screenshare.json")
	b, err := os.ReadFile(path)
	if err != nil {
		// First run: leave a template to fill in.
		tmpl, _ := json.MarshalIndent(fileConfig{Site: "", LocalPort: 8090}, "", "  ")
		os.WriteFile(path, append(tmpl, '\n'), 0o644)
		return fc
	}
	if err := json.Unmarshal(b, &fc); err != nil {
		log.Printf("screenshare.json: %v", err)
	}
	return fc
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
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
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

// runServer is -server mode: the site, plus the built-in TURN relay when
// TURN_PUBLIC_IP is set.
func runServer(ctx context.Context, web fs.FS, addr string) error {
	cfg := server.Config{Addr: addr, Web: web, TurnSecret: os.Getenv("TURN_SECRET"), TurnURLs: splitList(os.Getenv("TURN_URLS"))}
	if public := strings.TrimSpace(os.Getenv("TURN_PUBLIC_IP")); public != "" {
		tc, err := turnConfig(public, cfg.TurnSecret)
		if err != nil {
			return err
		}
		cfg.TurnSecret = tc.Secret
		if len(cfg.TurnURLs) == 0 {
			cfg.TurnURLs = tc.URLs()
		}
		go func() {
			if err := server.RunTURN(ctx, tc); err != nil {
				log.Fatal(err)
			}
		}()
	}
	log.Printf("ScreenShare %s server (TURN: %s)", version, strings.Join(cfg.TurnURLs, ", "))
	return server.Run(ctx, cfg)
}

func turnConfig(public, secret string) (server.TurnConfig, error) {
	tc := server.TurnConfig{Realm: envOr("TURN_REALM", "screenshare"), Secret: secret, RelayBind: os.Getenv("TURN_RELAY_BIND")}
	ip := net.ParseIP(public)
	if ip == nil {
		ips, err := net.LookupIP(public)
		if err != nil || len(ips) == 0 {
			return tc, fmt.Errorf("TURN_PUBLIC_IP: can't resolve %q", public)
		}
		ip = ips[0]
	}
	tc.PublicIP = ip
	port, err := strconv.Atoi(envOr("TURN_PORT", "3478"))
	if err != nil || port < 1 || port > 65535 {
		return tc, fmt.Errorf("TURN_PORT: invalid")
	}
	tc.Port = port
	lo, hi, ok := strings.Cut(envOr("TURN_RELAY_PORTS", "49152-65535"), "-")
	min, err1 := strconv.Atoi(strings.TrimSpace(lo))
	max, err2 := strconv.Atoi(strings.TrimSpace(hi))
	if !ok || err1 != nil || err2 != nil || min < 1024 || max > 65535 || min > max {
		return tc, fmt.Errorf("TURN_RELAY_PORTS: want e.g. 49152-65535")
	}
	tc.MinPort, tc.MaxPort = uint16(min), uint16(max)
	if tc.AllowPeers, err = server.ParseCIDRs(splitList(os.Getenv("TURN_ALLOW_PEERS"))); err != nil {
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
