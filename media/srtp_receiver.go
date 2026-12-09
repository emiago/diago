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
	"github.com/pion/transport/v4/replaydetector"
)

const (
	srtpRekeyGracePeriod   = 5 * time.Second
	srtpRekeyPendingPeriod = 32 * time.Second
	srtpReplayWindow       = 64
)

var errSRTPReplay = errors.New("SRTP packet outside replay window or already received")

type sdesKeyID [sha256.Size]byte

// Pion's replay error is private. Record the detector's rejection so the
// media read loop can discard that packet and continue.
type srtpReplayDetector struct {
	replaydetector.ReplayDetector
	rejected *bool
}

func (d srtpReplayDetector) Check(index uint64) (func() bool, bool) {
	accept, ok := d.ReplayDetector.Check(index)
	*d.rejected = !ok
	return accept, ok
}

func newSDESReceiveContext(param sdesKeyParam, profile srtp.ProtectionProfile) (*srtp.Context, srtpInboundPolicy, error) {
	policy := newSRTPInboundPolicy(param.lifetime)
	policy.replayRejected = new(bool)
	rtpDetector := func() replaydetector.ReplayDetector {
		return srtpReplayDetector{replaydetector.New(srtpReplayWindow, maxSRTPKeyLifetime-1), policy.replayRejected}
	}
	rtcpDetector := func() replaydetector.ReplayDetector {
		return srtpReplayDetector{replaydetector.New(srtpReplayWindow, maxSRTCPKeyLifetime-1), policy.replayRejected}
	}
	ctx, err := srtp.CreateContext(param.masterKey, param.masterSalt, profile,
		srtp.SRTPReplayDetectorFactory(rtpDetector), srtp.SRTCPReplayDetectorFactory(rtcpDetector))
	return ctx, policy, err
}

// srtpReceiver shares receive-key updates with readers on forked sessions.
type srtpReceiver struct {
	mu             sync.Mutex
	current        *srtp.Context
	currentKey     sdesKeyID
	pending        *srtp.Context
	pendingKey     sdesKeyID
	pendingUntil   time.Time
	previous       *srtp.Context
	previousUntil  time.Time
	currentPolicy  srtpInboundPolicy
	pendingPolicy  srtpInboundPolicy
	previousPolicy srtpInboundPolicy
	retiredKeys    map[sdesKeyID]struct{}
}

func newSRTPReceiver(ctx *srtp.Context) *srtpReceiver {
	return &srtpReceiver{current: ctx, currentPolicy: newSRTPInboundPolicy(0)}
}

// updateKey serializes negotiation with receive-side key promotion.
func (r *srtpReceiver) updateKey(ctx *srtp.Context, key sdesKeyID, policy srtpInboundPolicy, addressChanged bool) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	now := time.Now()
	r.expire(now)
	if _, retired := r.retiredKeys[key]; retired {
		return errors.New("SDES key was already retired")
	}
	var existing *srtpInboundPolicy
	switch {
	case key == r.currentKey:
		existing = &r.currentPolicy
	case r.pending != nil && key == r.pendingKey:
		existing = &r.pendingPolicy
	default:
		r.pending, r.pendingKey = ctx, key
		r.pendingPolicy = policy
		r.pendingUntil = now.Add(srtpRekeyPendingPeriod)
		return nil
	}
	if addressChanged {
		return errors.New("SDES address change requires a new key")
	}
	existing.restrictTo(policy)
	return nil
}

// Called only by decrypt while holding mu; policy travels with its context.
func (r *srtpReceiver) policy(ctx *srtp.Context) *srtpInboundPolicy {
	if ctx == r.current {
		return &r.currentPolicy
	}
	if ctx == r.pending {
		return &r.pendingPolicy
	}
	return &r.previousPolicy
}

func (r *srtpReceiver) expire(now time.Time) {
	if r.pending != nil && !now.Before(r.pendingUntil) {
		r.pending = nil
		r.pendingPolicy = srtpInboundPolicy{}
	}
	if r.previous != nil && !now.Before(r.previousUntil) {
		r.previous = nil
		r.previousPolicy = srtpInboundPolicy{}
	}
}

func (r *srtpReceiver) DecryptRTP(dst, encrypted []byte, header *rtp.Header) ([]byte, error) {
	return r.decrypt(encrypted, func(ctx *srtp.Context, data []byte) ([]byte, error) {
		policy := r.policy(ctx)
		if err := policy.checkRTP(); err != nil {
			return nil, err
		}
		plain, err := ctx.DecryptRTP(dst, data, header)
		if err == nil {
			policy.rtpPackets++
		}
		return plain, err
	})
}

func (r *srtpReceiver) DecryptRTCP(dst, encrypted []byte, header *rtcp.Header) ([]byte, error) {
	return r.decrypt(encrypted, func(ctx *srtp.Context, data []byte) ([]byte, error) {
		policy := r.policy(ctx)
		if err := policy.checkRTCP(); err != nil {
			return nil, err
		}
		plain, err := ctx.DecryptRTCP(dst, data, header)
		if err == nil {
			policy.rtcpPackets++
		}
		return plain, err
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
	tryDecrypt := func(ctx *srtp.Context, input []byte) ([]byte, error) {
		status := r.policy(ctx).replayRejected
		if status != nil {
			*status = false
		}
		data, err := decrypt(ctx, input)
		if status != nil && *status {
			return nil, errSRTPReplay
		}
		return data, err
	}
	data, err := tryDecrypt(r.current, encrypted)
	if err == nil {
		return data, nil
	}
	replay := errors.Is(err, errSRTPReplay)
	if r.pending != nil {
		candidateInput := bytes.Clone(saved)
		candidate, candidateErr := tryDecrypt(r.pending, candidateInput)
		if candidateErr == nil {
			if r.retiredKeys == nil {
				r.retiredKeys = make(map[sdesKeyID]struct{})
			}
			r.retiredKeys[r.currentKey] = struct{}{}
			r.previous, r.previousUntil = r.current, time.Now().Add(srtpRekeyGracePeriod)
			r.previousPolicy = r.currentPolicy
			r.current, r.currentKey = r.pending, r.pendingKey
			r.currentPolicy = r.pendingPolicy
			r.pending = nil
			r.pendingPolicy = srtpInboundPolicy{}
			return candidate, nil
		}
		replay = replay || errors.Is(candidateErr, errSRTPReplay)
	}
	if r.previous != nil {
		data, err = tryDecrypt(r.previous, saved)
		if err == nil {
			return data, nil
		}
	}
	if replay {
		return nil, errSRTPReplay
	}
	return nil, err
}
