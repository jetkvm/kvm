package native

import (
	"context"
	"testing"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/protobuf/proto"

	pb "github.com/jetkvm/kvm/internal/native/proto"
)

// snapshotClient is the native process. It keeps each snapshot request.
type snapshotClient struct {
	pb.NativeServiceClient
	requests []*pb.VideoSnapshotRequest
}

func (c *snapshotClient) VideoSnapshot(ctx context.Context, in *pb.VideoSnapshotRequest, opts ...grpc.CallOption) (*pb.VideoSnapshotResponse, error) {
	c.requests = append(c.requests, in)
	return &pb.VideoSnapshotResponse{Jpeg: []byte{0xff, 0xd8, 0xff, 0xd9}, SourceWidth: 1920, SourceHeight: 1080, Width: 1920, Height: 1080}, nil
}

func TestGRPCClientSendsTheSnapshotSize(t *testing.T) {
	fake := &snapshotClient{}
	client := &GRPCClient{client: fake}

	for _, c := range []struct {
		name string
		opts SnapshotOptions
		want *pb.VideoSnapshotRequest
	}{
		{
			name: "default size",
			opts: SnapshotOptions{Timeout: 500 * time.Millisecond},
			want: &pb.VideoSnapshotRequest{TimeoutMs: 500},
		},
		{
			name: "full size",
			opts: SnapshotOptions{MaxWidth: 1920, MaxHeight: 1920, Timeout: 500 * time.Millisecond},
			want: &pb.VideoSnapshotRequest{MaxWidth: 1920, MaxHeight: 1920, TimeoutMs: 500},
		},
		{
			name: "region at full size",
			opts: SnapshotOptions{CropX: 960, CropY: 540, CropWidth: 480, CropHeight: 270, MaxWidth: 1920, MaxHeight: 1920},
			want: &pb.VideoSnapshotRequest{CropX: 960, CropY: 540, CropWidth: 480, CropHeight: 270, MaxWidth: 1920, MaxHeight: 1920},
		},
	} {
		fake.requests = nil
		if _, err := client.VideoSnapshot(c.opts); err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		if len(fake.requests) != 1 || !proto.Equal(fake.requests[0], c.want) {
			t.Errorf("%s: requests %v, want %v", c.name, fake.requests, c.want)
		}
	}
}
