package conference

import (
	"context"
	"crypto/tls"
	"errors"
	"io"
	"net"
	"net/url"
	"strconv"

	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials"
	"google.golang.org/grpc/credentials/insecure"

	conferencev1 "room-booking/internal/conference/v1"
)

type provider interface {
	meeting(context.Context, string) (string, error)
	io.Closer
}

type grpcClient struct {
	conn    *grpc.ClientConn
	service conferencev1.ConferenceServiceClient
}

func newProvider(endpoint string) (provider, error) {
	u, err := url.Parse(endpoint)
	if err != nil {
		return nil, errors.New("invalid conference provider URL")
	}
	switch u.Scheme {
	case "http", "https":
		return newClient(endpoint)
	case "grpc", "grpcs":
		return newGRPCClient(u)
	default:
		return nil, errors.New("conference provider URL must use http, https, grpc or grpcs")
	}
}

func newGRPCClient(u *url.URL) (*grpcClient, error) {
	host, port, err := net.SplitHostPort(u.Host)
	n, portErr := strconv.ParseUint(port, 10, 16)
	if err != nil || portErr != nil || host == "" || n == 0 || u.User != nil ||
		u.EscapedPath() != "" || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" {
		return nil, errors.New("gRPC provider URL must contain only a host and numeric port")
	}
	creds := insecure.NewCredentials()
	if u.Scheme == "grpcs" {
		creds = credentials.NewTLS(&tls.Config{MinVersion: tls.VersionTLS12})
	}
	conn, err := grpc.NewClient("dns:///"+u.Host, grpc.WithTransportCredentials(creds),
		grpc.WithDefaultCallOptions(grpc.MaxCallRecvMsgSize(maxResponseSize)))
	if err != nil {
		return nil, err
	}
	return &grpcClient{conn: conn, service: conferencev1.NewConferenceServiceClient(conn)}, nil
}

func (c *grpcClient) meeting(ctx context.Context, id string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, providerTimeout)
	defer cancel()
	result, err := c.service.EnsureMeeting(ctx, &conferencev1.EnsureMeetingRequest{BookingId: id})
	if err != nil {
		return "", err
	}
	return checkedLink(result.GetConferenceLink())
}

func (c *grpcClient) Close() error { return c.conn.Close() }
