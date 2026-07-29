package main

import (
	"crypto/subtle"
	"flag"
	"fmt"
	"log"
	"net"
	"os"
	"os/signal"
	"strings"
	"syscall"

	"github.com/pion/turn/v4"
)

func main() {
	listenAddress := flag.String("listen-address", "0.0.0.0", "TURN listen address")
	port := flag.Int("port", 3479, "TURN UDP/TCP listen port")
	publicIPRaw := flag.String("public-ip", "", "public relay IPv4 address")
	realm := flag.String("realm", "p2peer", "TURN authentication realm")
	minPort := flag.Int("min-port", 49160, "minimum UDP relay port")
	maxPort := flag.Int("max-port", 49200, "maximum UDP relay port")
	flag.Parse()

	username := strings.TrimSpace(os.Getenv("P2PEER_TURN_USERNAME"))
	password := os.Getenv("P2PEER_TURN_PASSWORD")
	if username == "" || password == "" {
		log.Fatal("P2PEER_TURN_USERNAME and P2PEER_TURN_PASSWORD are required")
	}
	publicIP := net.ParseIP(strings.TrimSpace(*publicIPRaw))
	if publicIP == nil || publicIP.To4() == nil {
		log.Fatal("-public-ip must be a valid IPv4 address")
	}
	if *minPort <= 0 || *maxPort < *minPort || *maxPort > 65535 {
		log.Fatal("invalid relay port range")
	}

	udpListener, err := net.ListenPacket("udp4", fmt.Sprintf("%s:%d", *listenAddress, *port))
	if err != nil {
		log.Fatalf("listen TURN UDP: %v", err)
	}
	tcpListener, err := net.Listen("tcp4", fmt.Sprintf("%s:%d", *listenAddress, *port))
	if err != nil {
		_ = udpListener.Close()
		log.Fatalf("listen TURN TCP: %v", err)
	}

	authKey := turn.GenerateAuthKey(username, *realm, password)
	newRelayGenerator := func() turn.RelayAddressGenerator {
		return &turn.RelayAddressGeneratorPortRange{
			RelayAddress: publicIP,
			Address:      *listenAddress,
			MinPort:      uint16(*minPort),
			MaxPort:      uint16(*maxPort),
		}
	}
	server, err := turn.NewServer(turn.ServerConfig{
		Realm: *realm,
		AuthHandler: func(candidateUsername, candidateRealm string, _ net.Addr) ([]byte, bool) {
			if subtle.ConstantTimeCompare([]byte(candidateUsername), []byte(username)) != 1 || candidateRealm != *realm {
				return nil, false
			}
			return authKey, true
		},
		PacketConnConfigs: []turn.PacketConnConfig{{
			PacketConn:            udpListener,
			RelayAddressGenerator: newRelayGenerator(),
		}},
		ListenerConfigs: []turn.ListenerConfig{{
			Listener:              tcpListener,
			RelayAddressGenerator: newRelayGenerator(),
		}},
	})
	if err != nil {
		_ = udpListener.Close()
		_ = tcpListener.Close()
		log.Fatalf("create TURN server: %v", err)
	}

	log.Printf("P2PeeR TURN listening on %s:%d UDP/TCP; public relay %s ports %d-%d", *listenAddress, *port, publicIP, *minPort, *maxPort)
	signals := make(chan os.Signal, 1)
	signal.Notify(signals, syscall.SIGINT, syscall.SIGTERM)
	<-signals
	if err := server.Close(); err != nil {
		log.Printf("close TURN server: %v", err)
	}
}
