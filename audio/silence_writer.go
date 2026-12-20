package audio

import (
	"io"
	"sync/atomic"
)

// SilenceWriter discards incoming audio until Stop is called.
// The zero value is ready to use.
type SilenceWriter struct {
	stop atomic.Bool
}

// Write discards b without modifying it, or returns io.EOF while stopped.
func (w *SilenceWriter) Write(b []byte) (int, error) {
	if w.stop.Load() {
		return 0, io.EOF
	}
	return len(b), nil
}

// Start resumes the writer after Stop. It is safe to call concurrently.
func (w *SilenceWriter) Start() {
	w.stop.Store(false)
}

// Stop stops the writer until Start is called. It is safe to call concurrently.
func (w *SilenceWriter) Stop() {
	w.stop.Store(true)
}
