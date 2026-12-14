// Package servertls configures the identity presented by internal service listeners.
package servertls

import (
	"crypto/tls"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
)

// Load reads the service identity before startup. Both paths may be omitted for local HTTP or gRPC.
func Load() (*tls.Config, error) {
	certFile, keyFile := os.Getenv("SERVICE_TLS_CERT_FILE"), os.Getenv("SERVICE_TLS_KEY_FILE")
	if certFile == "" && keyFile == "" {
		return nil, nil
	}
	if certFile == "" || keyFile == "" {
		return nil, errors.New("SERVICE_TLS_CERT_FILE and SERVICE_TLS_KEY_FILE must both be set")
	}
	cert, err := tls.LoadX509KeyPair(certFile, keyFile)
	if err != nil {
		return nil, fmt.Errorf("load service TLS identity: %w", err)
	}
	return &tls.Config{MinVersion: tls.VersionTLS12, Certificates: []tls.Certificate{cert}}, nil
}

// ServeHTTP uses the server's preloaded certificate and net/http's HTTP/2 negotiation.
func ServeHTTP(srv *http.Server, listener net.Listener) error {
	if srv.TLSConfig != nil {
		return srv.ServeTLS(listener, "", "")
	}
	return srv.Serve(listener)
}
