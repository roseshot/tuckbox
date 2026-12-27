package main

import (
	"context"
	"net/netip"
	"testing"
)

func TestPublicStorageIP(t *testing.T) {
	for _, raw := range []string{
		"127.0.0.1", "10.0.0.1", "172.16.0.1", "192.168.0.1",
		"169.254.169.254", "100.64.0.1", "0.0.0.0", "224.0.0.1",
		"192.0.2.1", "198.18.0.1", "240.0.0.1", "::1", "::",
		"fc00::1", "fe80::1", "::ffff:127.0.0.1", "64:ff9b::a00:1",
		"2001:db8::1", "2002:7f00:1::1",
	} {
		if publicStorageIP(netip.MustParseAddr(raw)) {
			t.Errorf("accepted non-public address %s", raw)
		}
	}
	for _, raw := range []string{"8.8.8.8", "2606:4700::1111", "::ffff:8.8.8.8"} {
		if !publicStorageIP(netip.MustParseAddr(raw)) {
			t.Errorf("rejected public address %s", raw)
		}
	}
}

func TestDialPublicStorageRejectsUntrustedDestination(t *testing.T) {
	for _, address := range []string{
		"localhost:443", "127.0.0.1:443", "[::1]:443",
		"s3.us-east-1.amazonaws.com:80",
		"s3.us-east-1.amazonaws.com.example.org:443",
	} {
		conn, err := dialPublicStorage(context.Background(), "tcp", address)
		if conn != nil {
			conn.Close()
		}
		if err == nil {
			t.Errorf("accepted untrusted destination %s", address)
		}
	}
}
