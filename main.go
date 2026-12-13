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
	"embed"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"log"
	"os"
	"os/signal"
	"path/filepath"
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
	addr := flag.String("addr", ":8080", "listen address in -server mode")
	dryRun := flag.Bool("control-dry-run", false, "print remote-control input instead of performing it")
	noBrowser := flag.Bool("no-browser", false, "don't open the browser on start")
	flag.Parse()

	web, _ := fs.Sub(webFiles, "web")
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()

	if *serverMode {
		cfg := server.Config{Addr: *addr, Web: web, TurnSecret: os.Getenv("TURN_SECRET")}
		for _, u := range strings.Split(os.Getenv("TURN_URLS"), ",") {
			if u = strings.TrimSpace(u); u != "" {
				cfg.TurnURLs = append(cfg.TurnURLs, u)
			}
		}
		log.Printf("ScreenShare %s server (TURN: %d url(s))", version, len(cfg.TurnURLs))
		if err := server.Run(ctx, cfg); err != nil {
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
