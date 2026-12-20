package audio

import (
	"io"
	"sync/atomic"
)

// SilenceReader produces continuous signed PCM silence until Stop is called.
// The zero value is ready to use.
type SilenceReader struct {
	stop atomic.Bool
}

// Read fills b with silence, or returns io.EOF while stopped.
func (r *SilenceReader) Read(b []byte) (int, error) {
	if r.stop.Load() {
		return 0, io.EOF
	}
	clear(b)
	return len(b), nil
}

// Start resumes the reader after Stop. It is safe to call concurrently.
func (r *SilenceReader) Start() {
	r.stop.Store(false)
}

// Stop stops the reader until Start is called. It is safe to call concurrently.
func (r *SilenceReader) Stop() {
	r.stop.Store(true)
}
