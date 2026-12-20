package natpmp

import (
	"fmt"
	"net"
	"time"
)

const nAT_PMP_PORT = 5351
const nAT_TRIES = 9
const nAT_INITIAL_MS = 250

// A caller that implements the NAT-PMP RPC protocol.
type network struct {
	gateway net.IP
	local   net.IP
	port    int
}

func (n *network) call(msg []byte, timeout time.Duration) (result []byte, err error) {
	if len(n.gateway) == 0 || n.gateway.IsUnspecified() {
		return nil, fmt.Errorf("invalid gateway IP %v", n.gateway)
	}
	var server net.UDPAddr
	server.IP = n.gateway
	port := n.port
	if port == 0 {
		port = nAT_PMP_PORT
	}
	server.Port = port

	var localAddr *net.UDPAddr
	if len(n.local) > 0 {
		localAddr = &net.UDPAddr{IP: n.local}
	}
	conn, err := net.DialUDP("udp", localAddr, &server)
	if err != nil {
		return
	}
	defer conn.Close()

	// 16 bytes is the maximum valid result size; allocate 17 so oversized
	// replies are detected by protocolChecks instead of silently truncated.
	result = make([]byte, 17)

	var finalTimeout time.Time
	if timeout != 0 {
		finalTimeout = time.Now().Add(timeout)
	}

	needNewDeadline := true
	shouldWrite := true

	var tries uint
	for tries = 0; (tries < nAT_TRIES && finalTimeout.IsZero()) || time.Now().Before(finalTimeout); {
		if needNewDeadline {
			shift := tries
			if shift > 8 {
				shift = 8
			}
			nextDeadline := time.Now().Add((nAT_INITIAL_MS << shift) * time.Millisecond)
			err = conn.SetDeadline(minTime(nextDeadline, finalTimeout))
			if err != nil {
				return
			}
			needNewDeadline = false
		}
		if shouldWrite {
			_, err = conn.Write(msg)
			if err != nil {
				return
			}
			shouldWrite = false
		}
		var bytesRead int
		var remoteAddr *net.UDPAddr
		bytesRead, remoteAddr, err = conn.ReadFromUDP(result)
		if err != nil {
			if netErr, ok := err.(net.Error); ok && netErr.Timeout() {
				tries++
				needNewDeadline = true
				shouldWrite = true
				continue
			}
			return
		}
		if !remoteAddr.IP.Equal(n.gateway) {
			// Ignore stray packet without retransmitting or extending the deadline.
			continue
		}
		result = result[:bytesRead]
		return
	}
	err = fmt.Errorf("Timed out trying to contact gateway")
	return
}

func minTime(a, b time.Time) time.Time {
	if a.IsZero() {
		return b
	}
	if b.IsZero() {
		return a
	}
	if a.Before(b) {
		return a
	}
	return b
}
