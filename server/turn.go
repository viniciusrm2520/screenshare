package server

import (
	"context"
	"fmt"
	"log"
	"net"
	"strconv"

	"github.com/pion/turn/v4"
)

// TurnConfig runs a TURN relay inside this process, in place of coturn.
// Credentials use coturn's REST scheme (use-auth-secret), so other apps
// that already talk to coturn with the same secret (WebSpeak3) work too.
type TurnConfig struct {
	// Address browsers reach the relay at (the router's public IP).
	PublicIP net.IP
	// UDP and TCP port for TURN, e.g. 3478.
	Port int
	// Local address relay sockets bind to; empty means all interfaces.
	RelayBind string
	// Relay port range; forward it (UDP) on the router.
	MinPort, MaxPort uint16
	Realm            string
	Secret           string
	// Private ranges peers may still be relayed to (e.g. the LAN, so people
	// at home reach each other through the relay). Everything else private,
	// loopback, link-local or multicast is refused.
	AllowPeers []*net.IPNet
}

// URLs browsers get for this relay.
func (c TurnConfig) URLs() []string {
	host := net.JoinHostPort(c.PublicIP.String(), strconv.Itoa(c.Port))
	return []string{"turn:" + host + "?transport=udp", "turn:" + host + "?transport=tcp"}
}

var blockedPeers = mustCIDRs(
	"0.0.0.0/8", "10.0.0.0/8", "100.64.0.0/10", "127.0.0.0/8", "169.254.0.0/16",
	"172.16.0.0/12", "192.168.0.0/16", "224.0.0.0/3",
	"::/128", "::1/128", "fc00::/7", "fe80::/10", "ff00::/8",
)

func mustCIDRs(list ...string) []*net.IPNet {
	out := make([]*net.IPNet, 0, len(list))
	for _, s := range list {
		_, n, err := net.ParseCIDR(s)
		if err != nil {
			panic(err)
		}
		out = append(out, n)
	}
	return out
}

// ParseCIDRs reads "10.0.0.0/24, 192.168.1.0/24"; a bare IP means just it.
func ParseCIDRs(list []string) ([]*net.IPNet, error) {
	var out []*net.IPNet
	for _, s := range list {
		if ip := net.ParseIP(s); ip != nil {
			bits := 32
			if ip.To4() == nil {
				bits = 128
			}
			out = append(out, &net.IPNet{IP: ip, Mask: net.CIDRMask(bits, bits)})
			continue
		}
		_, n, err := net.ParseCIDR(s)
		if err != nil {
			return nil, fmt.Errorf("invalid range %q", s)
		}
		out = append(out, n)
	}
	return out, nil
}

// peerAllowed keeps the relay from being used to reach this server's own
// network: only public addresses, plus the ranges explicitly allowed.
func peerAllowed(ip net.IP, allow []*net.IPNet) bool {
	if v4 := ip.To4(); v4 != nil {
		ip = v4
	}
	for _, n := range allow {
		if n.Contains(ip) {
			return true
		}
	}
	for _, n := range blockedPeers {
		if n.Contains(ip) {
			return false
		}
	}
	return true
}

// RunTURN serves TURN over UDP and TCP until ctx ends.
func RunTURN(ctx context.Context, cfg TurnConfig) error {
	addr := net.JoinHostPort("", strconv.Itoa(cfg.Port))
	udp, err := net.ListenPacket("udp4", addr)
	if err != nil {
		return fmt.Errorf("turn: %w", err)
	}
	tcp, err := net.Listen("tcp4", addr)
	if err != nil {
		udp.Close()
		return fmt.Errorf("turn: %w", err)
	}
	bind := cfg.RelayBind
	if bind == "" {
		bind = "0.0.0.0"
	}
	relay := func() turn.RelayAddressGenerator {
		return &turn.RelayAddressGeneratorPortRange{
			RelayAddress: cfg.PublicIP,
			Address:      bind,
			MinPort:      cfg.MinPort,
			MaxPort:      cfg.MaxPort,
		}
	}
	permit := func(_ net.Addr, peer net.IP) bool {
		ok := peerAllowed(peer, cfg.AllowPeers)
		if !ok {
			log.Printf("turn: refused relay to %s", peer)
		}
		return ok
	}
	srv, err := turn.NewServer(turn.ServerConfig{
		Realm:             cfg.Realm,
		AuthHandler:       turn.LongTermTURNRESTAuthHandler(cfg.Secret, nil),
		PacketConnConfigs: []turn.PacketConnConfig{{PacketConn: udp, RelayAddressGenerator: relay(), PermissionHandler: permit}},
		ListenerConfigs:   []turn.ListenerConfig{{Listener: tcp, RelayAddressGenerator: relay(), PermissionHandler: permit}},
	})
	if err != nil {
		udp.Close()
		tcp.Close()
		return fmt.Errorf("turn: %w", err)
	}
	log.Printf("turn: listening on %s udp+tcp, relay %s ports %d-%d (bind %s)", addr, cfg.PublicIP, cfg.MinPort, cfg.MaxPort, bind)
	<-ctx.Done()
	return srv.Close()
}
