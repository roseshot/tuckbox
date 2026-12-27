package main

import (
	"context"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"time"
)

// Reject special-use ranges that IsGlobalUnicast alone does not exclude.
var blockedStorageNetworks = []netip.Prefix{
	netip.MustParsePrefix("0.0.0.0/8"),
	netip.MustParsePrefix("100.64.0.0/10"),
	netip.MustParsePrefix("192.0.0.0/24"),
	netip.MustParsePrefix("192.0.2.0/24"),
	netip.MustParsePrefix("198.18.0.0/15"),
	netip.MustParsePrefix("198.51.100.0/24"),
	netip.MustParsePrefix("203.0.113.0/24"),
	netip.MustParsePrefix("240.0.0.0/4"),
	netip.MustParsePrefix("64:ff9b::/96"),
	netip.MustParsePrefix("64:ff9b:1::/48"),
	netip.MustParsePrefix("100::/64"),
	netip.MustParsePrefix("2001::/23"),
	netip.MustParsePrefix("2001:db8::/32"),
	netip.MustParsePrefix("2002::/16"),
}

func publicStorageIP(ip netip.Addr) bool {
	ip = ip.Unmap()
	if !ip.IsGlobalUnicast() || ip.IsPrivate() || ip.Zone() != "" {
		return false
	}
	for _, prefix := range blockedStorageNetworks {
		if prefix.Contains(ip) {
			return false
		}
	}
	return true
}

func dialPublicStorage(ctx context.Context, network, address string) (net.Conn, error) {
	host, port, err := net.SplitHostPort(address)
	if err != nil || port != "443" ||
		(!validB2Host.MatchString(host) && !validR2Host.MatchString(host) && !validS3Host.MatchString(host)) {
		return nil, errors.New("untrusted storage destination")
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	ips, err := net.DefaultResolver.LookupNetIP(ctx, "ip", host)
	if err != nil {
		return nil, err
	}
	if len(ips) == 0 {
		return nil, errors.New("storage hostname has no addresses")
	}
	for _, ip := range ips {
		if !publicStorageIP(ip) {
			return nil, errors.New("storage hostname resolved to a non-public address")
		}
	}
	dialer := &net.Dialer{Timeout: 10 * time.Second, KeepAlive: 30 * time.Second}
	for _, ip := range ips {
		conn, dialErr := dialer.DialContext(ctx, network, net.JoinHostPort(ip.Unmap().String(), port))
		if dialErr == nil {
			return conn, nil
		}
		err = dialErr
	}
	return nil, err
}

func loadServer() (*server, error) {
	hostname, domain, err := parseNodeDomain(os.Getenv("NODE_DOMAIN"))
	if err != nil {
		return nil, err
	}
	tlsConfig, err := loadTLSConfig(hostname, os.Getenv("TLS_CERT_FILE"), os.Getenv("TLS_KEY_FILE"))
	if err != nil {
		return nil, err
	}
	secret := os.Getenv("DOWNLOAD_NODE_SECRET")
	if len(secret) < 32 {
		return nil, errors.New("DOWNLOAD_NODE_SECRET must be at least 32 characters")
	}
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.Proxy = nil
	transport.DialContext = dialPublicStorage
	transport.ResponseHeaderTimeout = 25 * time.Second
	transport.MaxIdleConnsPerHost = 16
	client := &http.Client{Transport: transport, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	cors := os.Getenv("CORS_ORIGIN")
	if cors != "" {
		parsed, err := url.Parse(cors)
		if err != nil || parsed.Scheme != "https" || parsed.Host == "" || parsed.User != nil ||
			parsed.Path != "" || parsed.RawQuery != "" || parsed.Fragment != "" {
			return nil, errors.New("CORS_ORIGIN must be an HTTPS origin")
		}
	}
	return &server{secret: []byte(secret), domain: domain, hostname: hostname,
		tlsConfig: tlsConfig, httpClient: client, now: time.Now, corsOrigin: cors}, nil
}

func main() {
	srv, err := loadServer()
	if err != nil {
		slog.Error("download node configuration error", "error", err)
		os.Exit(1)
	}
	address := os.Getenv("LISTEN_ADDR")
	if address == "" {
		if srv.tlsConfig == nil {
			address = ":8080"
		} else {
			address = ":8443"
		}
	}
	httpServer := &http.Server{Addr: address, Handler: srv.routes(), TLSConfig: srv.tlsConfig, ReadHeaderTimeout: 10 * time.Second, IdleTimeout: 90 * time.Second, MaxHeaderValueCount: 64}
	var serveErr error
	if srv.tlsConfig == nil {
		slog.Info("TuckBox download node listening with HTTP", "address", address, "domain", srv.domain)
		serveErr = httpServer.ListenAndServe()
	} else {
		slog.Info("TuckBox download node listening with HTTPS", "address", address, "domain", srv.domain)
		serveErr = httpServer.ListenAndServeTLS("", "")
	}
	if serveErr != nil && !errors.Is(serveErr, http.ErrServerClosed) {
		slog.Error("server stopped", "error", serveErr)
		os.Exit(1)
	}
}
