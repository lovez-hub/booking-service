package conference

import (
	"context"
	"testing"
	"time"

	"google.golang.org/grpc"

	conferencev1 "room-booking/internal/conference/v1"
)

type meetingRPC func(context.Context, *conferencev1.EnsureMeetingRequest, ...grpc.CallOption) (*conferencev1.EnsureMeetingResponse, error)

func (f meetingRPC) EnsureMeeting(ctx context.Context, req *conferencev1.EnsureMeetingRequest, opts ...grpc.CallOption) (*conferencev1.EnsureMeetingResponse, error) {
	return f(ctx, req, opts...)
}

func TestGRPCMeetingDeadlineAndLink(t *testing.T) {
	const id = "39d7f739-70e5-4afe-a37a-b53fa7e198b5"
	c := grpcClient{service: meetingRPC(func(ctx context.Context, req *conferencev1.EnsureMeetingRequest, _ ...grpc.CallOption) (*conferencev1.EnsureMeetingResponse, error) {
		deadline, ok := ctx.Deadline()
		if !ok || time.Until(deadline) > providerTimeout || req.GetBookingId() != id {
			t.Fatal("RPC must carry the booking UUID and a bounded deadline")
		}
		return &conferencev1.EnsureMeetingResponse{ConferenceLink: "javascript:void(0)"}, nil
	})}
	if _, err := c.meeting(t.Context(), id); err == nil {
		t.Fatal("unsafe conference link accepted")
	}
}

func TestGRPCProviderAddress(t *testing.T) {
	for _, invalid := range []string{"grpc://host", "grpc://:8085", "grpcs://user@host:443", "grpc://host:8085/path", "grpc://host:8085?q=1", "grpc://host:8085#id", "grpc://host:99999", "ftp://host"} {
		if _, err := newProvider(invalid); err == nil {
			t.Errorf("accepted provider %s", invalid)
		}
	}
	for _, valid := range []string{"grpc://[::1]:8085", "grpcs://provider.example.test:443"} {
		p, err := newProvider(valid)
		if err != nil {
			t.Fatal(err)
		}
		if err := p.Close(); err != nil {
			t.Fatal(err)
		}
	}
}
