package bep

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"path"
	"strings"
	"time"

	"github.com/google/uuid"
	bspb "google.golang.org/genproto/googleapis/bytestream"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/metadata"
)

// CASTarget is where the build tool stores blobs. The profile is uploaded there.
type CASTarget struct {
	Address  string // host:port
	Instance string
	Insecure bool // plaintext
}

// NewCASTarget accepts the address as build tools write it: host:port, or with
// a grpc:// (always plaintext) or grpcs:// scheme.
func NewCASTarget(address, instance string, insecure bool) *CASTarget {
	if address == "" {
		return nil
	}
	if a, ok := strings.CutPrefix(address, "grpc://"); ok {
		address, insecure = a, true
	} else if a, ok := strings.CutPrefix(address, "grpcs://"); ok {
		address = a
	}
	return &CASTarget{Address: address, Instance: instance, Insecure: insecure}
}

// bytestreamURI is the form Bazel uses in BuildToolLogs, which bep-nats reads
// back through the project's ByteStream client.
func (t CASTarget) bytestreamURI(hash string, size int) string {
	return fmt.Sprintf("bytestream://%s/%s", t.Address, path.Join(t.Instance, "blobs", hash, fmt.Sprint(size)))
}

const byteStreamChunk = 1 << 20

// uploadBlob writes data to the CAS with ByteStream and returns its URI.
// The credential helper is asked for headers for the CAS address.
func uploadBlob(ctx context.Context, t CASTarget, credentialHelper string, data []byte) (string, error) {
	sum := sha256.Sum256(data)
	hash := hex.EncodeToString(sum[:])

	creds := credentials.NewTLS(nil)
	if t.Insecure {
		creds = insecure.NewCredentials()
	}
	conn, err := grpc.NewClient(t.Address, grpc.WithTransportCredentials(creds))
	if err != nil {
		return "", err
	}
	defer func() { _ = conn.Close() }()

	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()

	if credentialHelper != "" && !t.Insecure {
		headers, _, helperErr := RunCredentialHelper(ctx, credentialHelper, "https://"+t.Address)
		if helperErr != nil {
			return "", fmt.Errorf("credential helper: %w", helperErr)
		}
		md := metadata.MD{}
		for k, v := range headers {
			md.Append(strings.ToLower(k), v...)
		}
		ctx = metadata.NewOutgoingContext(ctx, md)
	}

	stream, err := bspb.NewByteStreamClient(conn).Write(ctx)
	if err != nil {
		return "", err
	}
	resource := path.Join(t.Instance, "uploads", uuid.NewString(), "blobs", hash, fmt.Sprint(len(data)))
	for offset := 0; ; {
		end := min(offset+byteStreamChunk, len(data))
		req := &bspb.WriteRequest{WriteOffset: int64(offset), Data: data[offset:end], FinishWrite: end == len(data)}
		if offset == 0 {
			req.ResourceName = resource
		}
		if stream.Send(req) != nil {
			break // The real error comes from CloseAndRecv.
		}
		if end == len(data) {
			break
		}
		offset = end
	}
	resp, err := stream.CloseAndRecv()
	if err != nil {
		return "", fmt.Errorf("bytestream write %s: %w", resource, err)
	}
	if resp.GetCommittedSize() != int64(len(data)) {
		return "", fmt.Errorf("bytestream write committed %d of %d bytes", resp.GetCommittedSize(), len(data))
	}
	return t.bytestreamURI(hash, len(data)), nil
}
