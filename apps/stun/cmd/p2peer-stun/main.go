package main

import (
	"errors"
	"flag"
	"fmt"
	"log"
	"net"
	"os"
	"time"

	"github.com/pion/stun/v3"
)

var errNotBindingRequest = errors.New("not a STUN binding request")

func main() {
	listenAddr := flag.String("listen", ":3478", "UDP listen address")
	checkAddr := flag.String("check", "", "check a STUN server and exit")
	flag.Parse()

	if *checkAddr != "" {
		if err := checkServer(*checkAddr); err != nil {
			log.Fatal(err)
		}
		return
	}

	if err := serve(*listenAddr); err != nil {
		log.Fatal(err)
	}
}

func serve(listenAddr string) error {
	addr, err := net.ResolveUDPAddr("udp", listenAddr)
	if err != nil {
		return fmt.Errorf("resolve listen address: %w", err)
	}
	conn, err := net.ListenUDP("udp", addr)
	if err != nil {
		return fmt.Errorf("listen UDP: %w", err)
	}
	defer conn.Close()

	log.Printf("P2PeeR STUN listening on %s", conn.LocalAddr())
	buf := make([]byte, 1500)
	for {
		n, remote, err := conn.ReadFromUDP(buf)
		if err != nil {
			return fmt.Errorf("read UDP: %w", err)
		}
		response, err := buildBindingResponse(buf[:n], remote)
		if err != nil {
			if !errors.Is(err, errNotBindingRequest) {
				log.Printf("ignore packet from %s: %v", remote, err)
			}
			continue
		}
		if _, err := conn.WriteToUDP(response, remote); err != nil {
			log.Printf("reply to %s: %v", remote, err)
		}
	}
}

func buildBindingResponse(raw []byte, remote *net.UDPAddr) ([]byte, error) {
	request := &stun.Message{Raw: append([]byte(nil), raw...)}
	if err := request.Decode(); err != nil {
		return nil, fmt.Errorf("decode STUN message: %w", err)
	}
	if request.Type != stun.BindingRequest {
		return nil, errNotBindingRequest
	}

	response, err := stun.Build(
		stun.NewTransactionIDSetter(request.TransactionID),
		stun.BindingSuccess,
		&stun.XORMappedAddress{IP: remote.IP, Port: remote.Port},
		stun.Fingerprint,
	)
	if err != nil {
		return nil, fmt.Errorf("build STUN response: %w", err)
	}
	return response.Raw, nil
}

func checkServer(serverAddr string) error {
	conn, err := net.DialTimeout("udp", serverAddr, 3*time.Second)
	if err != nil {
		return fmt.Errorf("dial STUN server: %w", err)
	}
	defer conn.Close()
	if err := conn.SetDeadline(time.Now().Add(5 * time.Second)); err != nil {
		return err
	}

	request := stun.MustBuild(stun.TransactionID, stun.BindingRequest, stun.Fingerprint)
	if _, err := conn.Write(request.Raw); err != nil {
		return fmt.Errorf("send binding request: %w", err)
	}
	buf := make([]byte, 1500)
	n, err := conn.Read(buf)
	if err != nil {
		return fmt.Errorf("read binding response: %w", err)
	}
	response := &stun.Message{Raw: append([]byte(nil), buf[:n]...)}
	if err := response.Decode(); err != nil {
		return fmt.Errorf("decode binding response: %w", err)
	}
	var mapped stun.XORMappedAddress
	if err := mapped.GetFrom(response); err != nil {
		return fmt.Errorf("read mapped address: %w", err)
	}
	_, _ = fmt.Fprintf(os.Stdout, "STUN reachable; mapped address %s\n", mapped.String())
	return nil
}
