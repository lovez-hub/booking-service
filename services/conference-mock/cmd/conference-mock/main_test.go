package main

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/google/uuid"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/status"
	"google.golang.org/grpc/test/bufconn"

	conferencev1 "room-booking/internal/conference/v1"
)

func TestMeetingSurvivesRetryAndRestart(t *testing.T) {
	id := uuid.NewString()
	for range 2 {
		// A fresh handler represents a provider restart between attempts.
		r := httptest.NewRequest(http.MethodPut, "/meetings/"+id, nil)
		w := httptest.NewRecorder()
		handler().ServeHTTP(w, r)
		var reply struct {
			Link string `json:"conferenceLink"`
		}
		if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &reply) != nil || reply.Link != "https://meet.example.test/meetings/"+id {
			t.Fatalf("unexpected provider response: %d %s", w.Code, w.Body)
		}
		rpcReply, err := (meetingService{}).EnsureMeeting(t.Context(), &conferencev1.EnsureMeetingRequest{BookingId: id})
		if err != nil || rpcReply.GetConferenceLink() != reply.Link {
			t.Fatalf("gRPC meeting: link=%q error=%v", rpcReply.GetConferenceLink(), err)
		}
	}
	r := httptest.NewRequest(http.MethodPut, "/meetings/not-a-uuid", nil)
	w := httptest.NewRecorder()
	handler().ServeHTTP(w, r)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("invalid booking ID returned HTTP %d", w.Code)
	}
	if _, err := (meetingService{}).EnsureMeeting(t.Context(), &conferencev1.EnsureMeetingRequest{BookingId: "not-a-uuid"}); status.Code(err) != codes.InvalidArgument {
		t.Fatalf("invalid booking ID returned gRPC error %v", err)
	}
}

func TestGRPCServerTLS(t *testing.T) {
	fixture := httptest.NewTLSServer(http.NotFoundHandler())
	defer fixture.Close()
	roots := x509.NewCertPool()
	roots.AddCert(fixture.Certificate())
	server := newGRPCServer(&tls.Config{Certificates: fixture.TLS.Certificates, MinVersion: tls.VersionTLS12})
	listener := bufconn.Listen(1 << 20)
	go func() { _ = server.Serve(listener) }()
	defer server.Stop()
	for _, tt := range []struct {
		name  string
		creds credentials.TransportCredentials
		valid bool
	}{
		{"trusted", credentials.NewTLS(&tls.Config{RootCAs: roots, ServerName: "example.com", MinVersion: tls.VersionTLS12}), true},
		{"wrong-name", credentials.NewTLS(&tls.Config{RootCAs: roots, ServerName: "wrong.example", MinVersion: tls.VersionTLS12}), false},
		{"unknown-authority", credentials.NewTLS(&tls.Config{RootCAs: x509.NewCertPool(), ServerName: "example.com", MinVersion: tls.VersionTLS12}), false},
		{"plaintext", insecure.NewCredentials(), false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			client, err := grpc.NewClient("passthrough:///example.com", grpc.WithTransportCredentials(tt.creds),
				grpc.WithContextDialer(func(ctx context.Context, _ string) (net.Conn, error) { return listener.DialContext(ctx) }))
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = client.Close() }()
			id := uuid.NewString()
			ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
			defer cancel()
			resp, err := conferencev1.NewConferenceServiceClient(client).EnsureMeeting(ctx, &conferencev1.EnsureMeetingRequest{BookingId: id})
			if tt.valid && (err != nil || resp.GetConferenceLink() != "https://meet.example.test/meetings/"+id) {
				t.Fatalf("unexpected meeting response: %v", err)
			}
			if !tt.valid && err == nil {
				t.Fatal("connection without verified TLS succeeded")
			}
		})
	}
}
