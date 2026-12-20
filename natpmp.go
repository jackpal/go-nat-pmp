// Package natpmp implements the NAT-PMP protocol, typically supported by Apple
// routers and open source routers such as DD-WRT and Tomato.
//
// See https://tools.ietf.org/rfc/rfc6886.txt
//
// Usage:
//
//	client := natpmp.NewClient(gatewayIP)
//	response, err := client.GetExternalAddress()
package natpmp

import (
	"fmt"
	"math"
	"net"
	"time"
)

// The recommended mapping lifetime for AddPortMapping.
const RECOMMENDED_MAPPING_LIFETIME_SECONDS = 3600

// Interface used to make remote procedure calls.
type caller interface {
	call(msg []byte, timeout time.Duration) (result []byte, err error)
}

// Client is a NAT-PMP protocol client.
type Client struct {
	caller  caller
	timeout time.Duration
}

// Create a NAT-PMP client for the NAT-PMP server at the gateway.
// Uses default timeout which is around 128 seconds.
func NewClient(gateway net.IP) (nat *Client) {
	return &Client{&network{gateway: gateway}, 0}
}

// Create a NAT-PMP client for the NAT-PMP server at the gateway, bound to a specific local IP address.
// Uses default timeout which is around 128 seconds.
func NewClientWithLocal(gateway net.IP, local net.IP) (nat *Client) {
	return &Client{&network{gateway: gateway, local: local}, 0}
}

// Create a NAT-PMP client for the NAT-PMP server at the gateway, with a timeout.
// Timeout defines the total amount of time we will keep retrying before giving up.
func NewClientWithTimeout(gateway net.IP, timeout time.Duration) (nat *Client) {
	return &Client{&network{gateway: gateway}, timeout}
}

// Create a NAT-PMP client for the NAT-PMP server at the gateway, bound to a specific local IP address and with a timeout.
// Timeout defines the total amount of time we will keep retrying before giving up.
func NewClientWithLocalAndTimeout(gateway net.IP, local net.IP, timeout time.Duration) (nat *Client) {
	return &Client{&network{gateway: gateway, local: local}, timeout}
}

// Results of the NAT-PMP GetExternalAddress operation.
type GetExternalAddressResult struct {
	SecondsSinceStartOfEpoc uint32
	ExternalIPAddress       [4]byte
}

// Get the external address of the router.
//
// Note that this call can take up to 128 seconds to return.
func (n *Client) GetExternalAddress() (result *GetExternalAddressResult, err error) {
	msg := make([]byte, 2)
	msg[0] = 0 // Version 0
	msg[1] = 0 // OP Code 0
	response, err := n.rpc(msg, 12)
	if err != nil {
		return
	}
	result = &GetExternalAddressResult{}
	result.SecondsSinceStartOfEpoc = readNetworkOrderUint32(response[4:8])
	copy(result.ExternalIPAddress[:], response[8:12])
	return
}

// Results of the NAT-PMP AddPortMapping operation
type AddPortMappingResult struct {
	SecondsSinceStartOfEpoc      uint32
	InternalPort                 uint16
	MappedExternalPort           uint16
	PortMappingLifetimeInSeconds uint32
}

// Add (or delete) a port mapping. To delete a mapping, set the requestedExternalPort and lifetime to 0.
// Lifetime is specified in seconds.
// Note that this call can take up to 128 seconds to return.
func (n *Client) AddPortMapping(protocol string, internalPort, requestedExternalPort int, lifetime int) (result *AddPortMappingResult, err error) {
	var opcode byte
	if protocol == "udp" {
		opcode = 1
	} else if protocol == "tcp" {
		opcode = 2
	} else {
		err = fmt.Errorf("unknown protocol %v", protocol)
		return
	}
	if internalPort < 0 || internalPort > 65535 {
		err = fmt.Errorf("internalPort %d out of range (0-65535)", internalPort)
		return
	}
	if requestedExternalPort < 0 || requestedExternalPort > 65535 {
		err = fmt.Errorf("requestedExternalPort %d out of range (0-65535)", requestedExternalPort)
		return
	}
	if lifetime < 0 || int64(lifetime) > math.MaxUint32 {
		err = fmt.Errorf("lifetime %d out of range (0-4294967295 seconds)", lifetime)
		return
	}
	return n.addPortMapping(opcode, uint16(internalPort), uint16(requestedExternalPort), uint32(lifetime))
}

func (n *Client) addPortMapping(opcode byte, internalPort, requestedExternalPort uint16, lifetime uint32) (result *AddPortMappingResult, err error) {
	msg := make([]byte, 12)
	msg[0] = 0 // Version 0
	msg[1] = opcode
	// [2:3] is reserved.
	writeNetworkOrderUint16(msg[4:6], internalPort)
	writeNetworkOrderUint16(msg[6:8], requestedExternalPort)
	writeNetworkOrderUint32(msg[8:12], lifetime)
	response, err := n.rpc(msg, 16)
	if err != nil {
		return
	}
	result = &AddPortMappingResult{}
	result.SecondsSinceStartOfEpoc = readNetworkOrderUint32(response[4:8])
	result.InternalPort = readNetworkOrderUint16(response[8:10])
	result.MappedExternalPort = readNetworkOrderUint16(response[10:12])
	result.PortMappingLifetimeInSeconds = readNetworkOrderUint32(response[12:16])
	return
}

// Add (or delete) a port mapping using time.Duration for the lifetime.
// Pass 0 to delete a mapping. Positive durations must be at least 1 second (so
// sub-second durations are not silently truncated to 0 and treated as a delete)
// and at most math.MaxUint32 seconds.
// Note that this call can take up to 128 seconds to return.
func (n *Client) AddPortMappingWithDuration(protocol string, internalPort, requestedExternalPort int, duration time.Duration) (result *AddPortMappingResult, err error) {
	if duration < 0 {
		return nil, fmt.Errorf("duration %v must not be negative", duration)
	}
	if duration > 0 && duration < time.Second {
		return nil, fmt.Errorf("duration %v must be 0 or at least 1s", duration)
	}
	var opcode byte
	switch protocol {
	case "udp":
		opcode = 1
	case "tcp":
		opcode = 2
	default:
		return nil, fmt.Errorf("unknown protocol %v", protocol)
	}
	if internalPort < 0 || internalPort > 65535 {
		return nil, fmt.Errorf("internalPort %d out of range (0-65535)", internalPort)
	}
	if requestedExternalPort < 0 || requestedExternalPort > 65535 {
		return nil, fmt.Errorf("requestedExternalPort %d out of range (0-65535)", requestedExternalPort)
	}
	seconds := int64(duration / time.Second)
	if seconds > math.MaxUint32 {
		return nil, fmt.Errorf("duration %v out of range (0-%d seconds)", duration, uint64(math.MaxUint32))
	}
	return n.addPortMapping(opcode, uint16(internalPort), uint16(requestedExternalPort), uint32(seconds))
}

func (n *Client) rpc(msg []byte, resultSize int) (result []byte, err error) {
	result, err = n.caller.call(msg, n.timeout)
	if err != nil {
		return
	}
	err = protocolChecks(msg, resultSize, result)
	return
}

func protocolChecks(msg []byte, resultSize int, result []byte) (err error) {
	if len(result) < 4 {
		err = fmt.Errorf("unexpected result size %d, expected %d", len(result), resultSize)
		return
	}
	if result[0] != 0 {
		if result[0] == 2 {
			err = fmt.Errorf("unknown protocol version 2 (server responded with PCP / Port Control Protocol)")
		} else {
			err = fmt.Errorf("unknown protocol version %d", result[0])
		}
		return
	}
	resultCode := readNetworkOrderUint16(result[2:4])
	// Per RFC 6886 Section 3.5, Unsupported Version (1) may carry opcode 0.
	if resultCode == 1 {
		err = fmt.Errorf("Non-zero result code 1 (Unsupported Version)")
		return
	}
	expectedOp := msg[1] | 0x80
	if result[1] != expectedOp {
		err = fmt.Errorf("Unexpected opcode %d. Expected %d", result[1], expectedOp)
		return
	}
	if resultCode != 0 {
		var desc string
		switch resultCode {
		case 2:
			desc = "Not Authorized/Refused"
		case 3:
			desc = "Network Failure (box has no DHCP lease or external IP)"
		case 4:
			desc = "Out of resources"
		case 5:
			desc = "Unsupported opcode"
		}
		if desc != "" {
			err = fmt.Errorf("Non-zero result code %d (%s)", resultCode, desc)
		} else {
			err = fmt.Errorf("Non-zero result code %d", resultCode)
		}
		return
	}
	if len(result) != resultSize {
		err = fmt.Errorf("unexpected result size %d, expected %d", len(result), resultSize)
		return
	}
	// If we got here the RPC is good.
	return
}

func writeNetworkOrderUint16(buf []byte, d uint16) {
	buf[0] = byte(d >> 8)
	buf[1] = byte(d)
}

func writeNetworkOrderUint32(buf []byte, d uint32) {
	buf[0] = byte(d >> 24)
	buf[1] = byte(d >> 16)
	buf[2] = byte(d >> 8)
	buf[3] = byte(d)
}

func readNetworkOrderUint16(buf []byte) uint16 {
	return (uint16(buf[0]) << 8) | uint16(buf[1])
}

func readNetworkOrderUint32(buf []byte) uint32 {
	return (uint32(buf[0]) << 24) | (uint32(buf[1]) << 16) | (uint32(buf[2]) << 8) | uint32(buf[3])
}
