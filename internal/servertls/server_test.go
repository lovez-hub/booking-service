package servertls

import (
	"crypto/tls"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

func TestLoadServiceIdentity(t *testing.T) {
	t.Setenv("SERVICE_TLS_CERT_FILE", "")
	t.Setenv("SERVICE_TLS_KEY_FILE", "")
	if cfg, err := Load(); err != nil || cfg != nil {
		t.Fatalf("unexpected default TLS config: present=%t err=%v", cfg != nil, err)
	}
	for _, paths := range [][2]string{{"missing", ""}, {"", "missing"}, {"missing", "missing"}} {
		t.Setenv("SERVICE_TLS_CERT_FILE", paths[0])
		t.Setenv("SERVICE_TLS_KEY_FILE", paths[1])
		if _, err := Load(); err == nil {
			t.Fatalf("accepted invalid identity paths %v", paths)
		}
	}
}

func TestServeHTTPS(t *testing.T) {
	fixture := httptest.NewTLSServer(http.NotFoundHandler())
	defer fixture.Close()
	cert := fixture.TLS.Certificates[0]
	keyDER, err := x509.MarshalPKCS8PrivateKey(cert.PrivateKey)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	certFile, keyFile := filepath.Join(dir, "server.pem"), filepath.Join(dir, "server.key")
	if err := os.WriteFile(certFile, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: cert.Certificate[0]}), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(keyFile, pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: keyDER}), 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("SERVICE_TLS_CERT_FILE", certFile)
	t.Setenv("SERVICE_TLS_KEY_FILE", keyFile)
	cfg, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	server := &http.Server{TLSConfig: cfg, Handler: http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	})}
	done := make(chan error, 1)
	go func() { done <- ServeHTTP(server, listener) }()
	defer func() {
		_ = server.Close()
		if err := <-done; !errors.Is(err, http.ErrServerClosed) {
			t.Errorf("stop service: %v", err)
		}
	}()
	client := fixture.Client()
	client.Transport.(*http.Transport).ForceAttemptHTTP2 = true
	addr := listener.Addr().String()
	resp, err := client.Get("https://" + addr)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusNoContent || resp.TLS.NegotiatedProtocol != "h2" || resp.TLS.Version < tls.VersionTLS12 {
		t.Fatalf("status=%d negotiated=%q TLS=%d", resp.StatusCode, resp.TLS.NegotiatedProtocol, resp.TLS.Version)
	}
	resp, err = client.Get("http://" + addr)
	if err == nil {
		_, _ = io.Copy(io.Discard, resp.Body)
		_ = resp.Body.Close()
		if resp.StatusCode == http.StatusNoContent {
			t.Fatal("served the application over plaintext on its HTTPS listener")
		}
	}
}
