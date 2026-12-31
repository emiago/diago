// SPDX-License-Identifier: MPL-2.0

package media

import (
	"bytes"
	"crypto/sha256"
	"errors"
	"sync"
	"time"

	"github.com/pion/rtcp"
	"github.com/pion/rtp"
	"github.com/pion/srtp/v3"
)

const (
	srtpRekeyGracePeriod   = 5 * time.Second
	srtpRekeyPendingPeriod = 32 * time.Second
)

type sdesKeyID [sha256.Size]byte

// srtpReceiver shares receive-key updates with readers on forked sessions.
type srtpReceiver struct {
	mu            sync.Mutex
	current       *srtp.Context
	currentKey    sdesKeyID
	pending       *srtp.Context
	pendingKey    sdesKeyID
	pendingUntil  time.Time
	previous      *srtp.Context
	previousUntil time.Time
	retiredKeys   map[sdesKeyID]struct{}
}

func newSRTPReceiver(ctx *srtp.Context) *srtpReceiver {
	return &srtpReceiver{current: ctx}
}

// updateKey serializes negotiation with receive-side key promotion.
func (r *srtpReceiver) updateKey(ctx *srtp.Context, key sdesKeyID, addressChanged bool) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	now := time.Now()
	r.expire(now)
	if _, retired := r.retiredKeys[key]; retired {
		return errors.New("SDES key was already retired")
	}
	if key == r.currentKey || (r.pending != nil && key == r.pendingKey) {
		if addressChanged {
			return errors.New("SDES address change requires a new key")
		}
		return nil
	}
	r.pending, r.pendingKey = ctx, key
	r.pendingUntil = now.Add(srtpRekeyPendingPeriod)
	return nil
}

func (r *srtpReceiver) expire(now time.Time) {
	if r.pending != nil && !now.Before(r.pendingUntil) {
		r.pending = nil
	}
	if r.previous != nil && !now.Before(r.previousUntil) {
		r.previous = nil
	}
}

func (r *srtpReceiver) DecryptRTP(dst, encrypted []byte, header *rtp.Header) ([]byte, error) {
	return r.decrypt(encrypted, func(ctx *srtp.Context, data []byte) ([]byte, error) {
		return ctx.DecryptRTP(dst, data, header)
	})
}

func (r *srtpReceiver) DecryptRTCP(dst, encrypted []byte, header *rtcp.Header) ([]byte, error) {
	return r.decrypt(encrypted, func(ctx *srtp.Context, data []byte) ([]byte, error) {
		return ctx.DecryptRTCP(dst, data, header)
	})
}

func (r *srtpReceiver) decrypt(encrypted []byte, decrypt func(*srtp.Context, []byte) ([]byte, error)) ([]byte, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.expire(time.Now())
	// Failed in-place decryption may modify the input before a retry.
	var saved []byte
	if r.pending != nil || r.previous != nil {
		saved = bytes.Clone(encrypted)
	}
	data, err := decrypt(r.current, encrypted)
	if err == nil {
		return data, nil
	}
	if r.pending != nil {
		candidateInput := bytes.Clone(saved)
		candidate, candidateErr := decrypt(r.pending, candidateInput)
		if candidateErr == nil {
			if r.retiredKeys == nil {
				r.retiredKeys = make(map[sdesKeyID]struct{})
			}
			r.retiredKeys[r.currentKey] = struct{}{}
			r.previous, r.previousUntil = r.current, time.Now().Add(srtpRekeyGracePeriod)
			r.current, r.currentKey = r.pending, r.pendingKey
			r.pending = nil
			return candidate, nil
		}
	}
	if r.previous != nil {
		return decrypt(r.previous, saved)
	}
	return nil, err
}
