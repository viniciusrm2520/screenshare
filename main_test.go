package main

import (
	"context"
	"io/fs"
	"net/http"
	"strings"
	"testing"
	"time"
)

func healthy(addr string) bool {
	c := http.Client{Timeout: time.Second}
	r, err := c.Get("http://" + addr + "/healthz")
	if err != nil {
		return false
	}
	r.Body.Close()
	return r.StatusCode == 200
}

func waitFor(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for end := time.Now().Add(3 * time.Second); time.Now().Before(end); time.Sleep(50 * time.Millisecond) {
		if ok() {
			return
		}
	}
	t.Fatalf("timed out waiting for %s", what)
}

func TestServerCtlOnOffOn(t *testing.T) {
	web, _ := fs.Sub(webFiles, "web")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	c := &serverCtl{ctx: ctx, web: web}
	s := serverSettings{Addr: "127.0.0.1:18096"}

	c.set(true, s)
	waitFor(t, "server up", func() bool { return healthy(s.Addr) })
	if st := c.getStatus(); !strings.Contains(st, "ligado") {
		t.Fatalf("status %q", st)
	}
	c.set(false, s)
	if healthy(s.Addr) {
		t.Fatal("still serving after off")
	}
	c.set(true, s) // same port again right away
	waitFor(t, "server up again", func() bool { return healthy(s.Addr) })
	c.set(false, s)
}

func TestServerCtlError(t *testing.T) {
	web, _ := fs.Sub(webFiles, "web")
	c := &serverCtl{ctx: context.Background(), web: web}
	c.set(true, serverSettings{Addr: "127.0.0.1:18097", TurnPublicIP: "127.0.0.1", TurnRelayPorts: "bad"})
	waitFor(t, "error status", func() bool { return strings.Contains(c.getStatus(), "erro") })
	c.set(false, serverSettings{})
}

func TestConfigSaveKeepsFields(t *testing.T) {
	dir := t.TempDir()
	fc, err := loadConfig(dir) // writes the template
	if err != nil || fc.Server.Addr != ":8080" || fc.Site != defaultSite {
		t.Fatalf("template: %+v %v", fc, err)
	}
	fc.Site = "https://tela.example.com"
	fc.ServerMode = true
	if err := saveConfig(dir, fc); err != nil {
		t.Fatal(err)
	}
	got, err := loadConfig(dir)
	if err != nil || got != fc {
		t.Fatalf("got %+v, want %+v (%v)", got, fc, err)
	}
}

func TestCleanSite(t *testing.T) {
	for in, want := range map[string]string{
		"":                                "",
		"  ":                              "",
		"Local":                           "local",
		"tela.example.com":                "https://tela.example.com",
		"https://Tela.Example.com/":       "https://tela.example.com",
		"https://tela.example.com/r/sala": "https://tela.example.com",
		"http://10.0.0.100:8080":          "http://10.0.0.100:8080",
	} {
		if got, err := cleanSite(in); err != nil || got != want {
			t.Errorf("cleanSite(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
	for _, in := range []string{"ftp://x.com", "https://", "https://a b.com"} {
		if got, err := cleanSite(in); err == nil {
			t.Errorf("cleanSite(%q) = %q, want an error", in, got)
		}
	}
}

func TestSiteCtlLocalOnOff(t *testing.T) {
	web, _ := fs.Sub(webFiles, "web")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	c := &siteCtl{ctx: ctx, web: web}
	c.set("local", 18098)
	if c.get() != "http://localhost:18098" {
		t.Fatalf("site %q", c.get())
	}
	waitFor(t, "local site up", func() bool { return healthy("127.0.0.1:18098") })
	c.set("https://tela.example.com", 18098)
	if c.get() != "https://tela.example.com" || healthy("127.0.0.1:18098") {
		t.Fatalf("site %q, local still serving: %v", c.get(), healthy("127.0.0.1:18098"))
	}
	c.set("local", 18098) // back to local on the same port
	waitFor(t, "local site up again", func() bool { return healthy("127.0.0.1:18098") })
	c.set("", 18098)
	if c.get() != defaultSite || healthy("127.0.0.1:18098") {
		t.Fatalf("empty: site %q, want the default", c.get())
	}
}
