// Package netguard keeps the hub's outbound requests (monitor checks,
// registry lookups, favicon fetches) away from cloud metadata services.
package netguard

import (
	"errors"
	"net"
	"syscall"
)

// ErrBlockedAddress is returned when a check would connect to a cloud
// metadata service.
var ErrBlockedAddress = errors.New("this address is blocked: it is the cloud provider's metadata service")

// blockedIPs are cloud metadata endpoints outside the link-local ranges.
var blockedIPs = []net.IP{
	net.ParseIP("100.100.100.200"), // Alibaba Cloud
	net.ParseIP("fd00:ec2::254"),   // AWS over IPv6
}

// Dialer refuses link-local addresses (169.254.0.0/16, fe80::/10),
// where cloud providers serve instance metadata and credentials. Monitors
// are set by editors and their results echo what they read (a JSON value,
// a keyword), so without this an editor could read the VPS's cloud
// credentials. The check runs on the resolved address, so DNS names
// pointing there are refused too.
func Dialer() *net.Dialer {
	return &net.Dialer{Control: func(_, address string, _ syscall.RawConn) error {
		host, _, err := net.SplitHostPort(address)
		if err != nil {
			return err
		}
		if Blocked(net.ParseIP(host)) {
			return ErrBlockedAddress
		}
		return nil
	}}
}

// Blocked reports whether ip is a metadata address the hub never dials.
func Blocked(ip net.IP) bool {
	if ip == nil {
		return false
	}
	if ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() {
		return true
	}
	for _, b := range blockedIPs {
		if b.Equal(ip) {
			return true
		}
	}
	return false
}
