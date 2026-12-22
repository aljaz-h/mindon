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

// ErrPrivateAddress is returned when PublicDialer would leave the internet.
var ErrPrivateAddress = errors.New("this address is not on the public internet")

// PublicDialer connects only to public internet addresses. It is for URLs
// any signed-in person can set, like a browser's push endpoint, which must
// not become a way to reach the hub's own network.
func PublicDialer() *net.Dialer {
	return &net.Dialer{Control: func(_, address string, _ syscall.RawConn) error {
		host, _, err := net.SplitHostPort(address)
		if err != nil {
			return err
		}
		if !public(net.ParseIP(host)) {
			return ErrPrivateAddress
		}
		return nil
	}}
}

var sharedRange = net.IPNet{IP: net.IPv4(100, 64, 0, 0).To4(), Mask: net.CIDRMask(10, 32)} // CGNAT, Tailscale

func public(ip net.IP) bool {
	return ip != nil && !Blocked(ip) && ip.IsGlobalUnicast() && !ip.IsPrivate() && !ip.IsLoopback() && !sharedRange.Contains(ip)
}
