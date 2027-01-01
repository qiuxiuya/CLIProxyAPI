package helps

import (
	"fmt"
	"io"
)

// MaxUpstreamResponseBytes bounds a single non-streaming upstream response body
// that is read wholesale into memory. Without a cap a misbehaving or oversized
// upstream response can grow the heap without limit and starve the host. Callers
// may pass a smaller limit when their protocol has its own bound.
const MaxUpstreamResponseBytes int64 = 64 << 20 // 64 MiB

// ReadAllBounded reads r until EOF but fails once the payload exceeds limit.
// A non-positive limit falls back to MaxUpstreamResponseBytes so no call site
// can opt into an unbounded read by accident; paths that are expected to stream
// must keep reading incrementally instead of using this helper.
func ReadAllBounded(r io.Reader, limit int64) ([]byte, error) {
	if limit <= 0 {
		limit = MaxUpstreamResponseBytes
	}
	data, err := io.ReadAll(io.LimitReader(r, limit+1))
	if err != nil {
		return data, err
	}
	if int64(len(data)) > limit {
		return data[:limit], fmt.Errorf("upstream response exceeds %d bytes", limit)
	}
	return data, nil
}
