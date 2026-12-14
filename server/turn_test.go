package server

import (
	"context"
	"crypto/hmac"
	"crypto/sha1"
	"encoding/base64"
	"fmt"
	"net"
	"testing"
	"time"

	"github.com/pion/turn/v4"
)

func TestPeerAllowed(t *testing.T) {
	lan, _ := ParseCIDRs([]string{"10.0.0.0/24"})
	cases := map[string]bool{
		"8.8.8.8":         true,
		"191.36.189.153":  true,
		"10.0.0.50":       true, // allowed LAN
		"10.0.1.5":        false,
		"192.168.1.1":     false,
		"172.17.0.1":      false,
		"127.0.0.1":       false,
		"169.254.1.1":     false,
		"100.100.1.1":     false,
		"239.1.1.1":       false,
		"::1":             false,
		"fd00::1":         false,
		"::ffff:10.0.1.5": false,
		"2001:db8::1":     true,
	}
	for s, want := range cases {
		if got := peerAllowed(net.ParseIP(s), lan); got != want {
			t.Errorf("peerAllowed(%s) = %v, want %v", s, got, want)
		}
	}
}

func freePort(t *testing.T) int {
	l, err := net.ListenPacket("udp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	return l.LocalAddr().(*net.UDPAddr).Port
}

// A real allocation with a coturn-style REST credential, relaying to a
// peer that is allowed, and refused for one that isn't.
func TestTURNRelay(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	port := freePort(t)
	allow, _ := ParseCIDRs([]string{"127.0.0.1"})
	cfg := TurnConfig{
		PublicIP: net.ParseIP("127.0.0.1"), Port: port, RelayBind: "127.0.0.1",
		MinPort: 40000, MaxPort: 40100, Realm: "test", Secret: "s3cret", AllowPeers: allow,
	}
	go RunTURN(ctx, cfg)
	time.Sleep(200 * time.Millisecond)

	user := fmt.Sprintf("%d:screenshare", time.Now().Add(time.Hour).Unix())
	mac := hmac.New(sha1.New, []byte(cfg.Secret))
	mac.Write([]byte(user))
	pass := base64.StdEncoding.EncodeToString(mac.Sum(nil))

	conn, err := net.ListenPacket("udp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	server := fmt.Sprintf("127.0.0.1:%d", port)
	client, err := turn.NewClient(&turn.ClientConfig{
		STUNServerAddr: server, TURNServerAddr: server, Conn: conn,
		Username: user, Password: pass, Realm: cfg.Realm,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	if err := client.Listen(); err != nil {
		t.Fatal(err)
	}
	relay, err := client.Allocate()
	if err != nil {
		t.Fatalf("allocate: %v", err)
	}
	defer relay.Close()
	ra := relay.LocalAddr().(*net.UDPAddr)
	if !ra.IP.Equal(cfg.PublicIP) || ra.Port < 40000 || ra.Port > 40100 {
		t.Fatalf("relay address %v outside the configured range", ra)
	}

	// Allowed peer: data arrives.
	peer, err := net.ListenPacket("udp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer peer.Close()
	if _, err := relay.WriteTo([]byte("oi"), peer.LocalAddr()); err != nil {
		t.Fatalf("write to allowed peer: %v", err)
	}
	peer.SetReadDeadline(time.Now().Add(3 * time.Second))
	buf := make([]byte, 64)
	n, from, err := peer.ReadFrom(buf)
	if err != nil || string(buf[:n]) != "oi" {
		t.Fatalf("peer got %q, %v", buf[:n], err)
	}
	if from.(*net.UDPAddr).Port != ra.Port {
		t.Fatalf("data came from %v, want relay port %d", from, ra.Port)
	}

	// Blocked peer (private, not in the allow list): permission refused.
	if _, err := relay.WriteTo([]byte("x"), &net.UDPAddr{IP: net.ParseIP("10.9.9.9"), Port: 9}); err == nil {
		t.Fatal("relay to a blocked private address should fail")
	}

	// Wrong secret: allocation refused.
	conn2, _ := net.ListenPacket("udp4", "127.0.0.1:0")
	defer conn2.Close()
	bad, _ := turn.NewClient(&turn.ClientConfig{
		STUNServerAddr: server, TURNServerAddr: server, Conn: conn2,
		Username: user, Password: "wrong", Realm: cfg.Realm,
	})
	defer bad.Close()
	bad.Listen()
	if _, err := bad.Allocate(); err == nil {
		t.Fatal("allocation with a wrong password should fail")
	}
}
