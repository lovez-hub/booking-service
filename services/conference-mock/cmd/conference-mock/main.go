// Command conference-mock serves the development meeting provider.
package main

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/google/uuid"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials"
	"google.golang.org/grpc/status"

	conferencev1 "room-booking/internal/conference/v1"
	"room-booking/internal/servertls"
)

// A mock meeting is named by its booking UUID, including after a provider restart.
func meetingLink(raw string) (string, error) {
	id, err := uuid.Parse(raw)
	if err != nil || len(raw) != 36 {
		return "", errors.New("invalid booking ID")
	}
	return "https://meet.example.test/meetings/" + id.String(), nil
}

type meetingService struct {
	conferencev1.UnimplementedConferenceServiceServer
}

func (meetingService) EnsureMeeting(_ context.Context, req *conferencev1.EnsureMeetingRequest) (*conferencev1.EnsureMeetingResponse, error) {
	link, err := meetingLink(req.GetBookingId())
	if err != nil {
		return nil, status.Error(codes.InvalidArgument, err.Error())
	}
	return &conferencev1.EnsureMeetingResponse{ConferenceLink: link}, nil
}

func handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /_info", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	})
	mux.HandleFunc("PUT /meetings/{bookingId}", func(w http.ResponseWriter, r *http.Request) {
		link, err := meetingLink(r.PathValue("bookingId"))
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]string{"conferenceLink": link})
	})
	return mux
}

func newGRPCServer(serverTLS *tls.Config) *grpc.Server {
	opts := []grpc.ServerOption{grpc.MaxRecvMsgSize(16 << 10)}
	if serverTLS != nil {
		opts = append(opts, grpc.Creds(credentials.NewTLS(serverTLS)))
	}
	server := grpc.NewServer(opts...)
	conferencev1.RegisterConferenceServiceServer(server, meetingService{})
	return server
}

func run(ctx context.Context, address, grpcAddress string) error {
	serverTLS, err := servertls.Load()
	if err != nil {
		return err
	}
	httpListener, err := net.Listen("tcp", address)
	if err != nil {
		return err
	}
	defer func() { _ = httpListener.Close() }()
	server := &http.Server{
		TLSConfig: serverTLS,
		Handler:   handler(), ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout: 5 * time.Second, WriteTimeout: 5 * time.Second, IdleTimeout: 30 * time.Second,
	}
	done := make(chan error, 2)
	var rpc *grpc.Server
	if grpcAddress != "" {
		listener, err := net.Listen("tcp", grpcAddress)
		if err != nil {
			return err
		}
		rpc = newGRPCServer(serverTLS)
		go func() { done <- rpc.Serve(listener) }()
	}
	go func() { done <- servertls.ServeHTTP(server, httpListener) }()
	select {
	case err = <-done:
	case <-ctx.Done():
	}
	shutdown, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if rpc != nil {
		stop := context.AfterFunc(shutdown, rpc.Stop)
		rpc.GracefulStop()
		stop()
	}
	if drainErr := server.Shutdown(shutdown); drainErr != nil {
		_ = server.Close()
		return errors.Join(err, drainErr)
	}
	return err
}

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	address := os.Getenv("HTTP_ADDR")
	if address == "" {
		address = ":8082"
	}
	if err := run(ctx, address, os.Getenv("GRPC_ADDR")); err != nil && !errors.Is(err, http.ErrServerClosed) {
		slog.Error("conference mock stopped", "error", err)
		os.Exit(1)
	}
}
