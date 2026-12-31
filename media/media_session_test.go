// SPDX-License-Identifier: MPL-2.0
// SPDX-FileCopyrightText: Copyright (c) 2024, Emir Aganovic

package media

import (
	"bytes"
	"io"
	"net"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/emiago/diago/media/sdp"
	"github.com/emiago/sipgo/fakes"
	"github.com/pion/rtcp"
	"github.com/pion/rtp"
	"github.com/pion/srtp/v3"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestMediaPortRange(t *testing.T) {
	RTPPortStart = 5000
	RTPPortEnd = 5010

	sessions := []*MediaSession{}
	for i := RTPPortStart; i < RTPPortEnd; i += 2 {
		require.Equal(t, i-RTPPortStart, int(rtpPortOffset.Load()))
		mess, err := NewMediaSession(net.IPv4(127, 0, 0, 1), 0)
		t.Log(mess.rtpConn.LocalAddr(), mess.rtcpConn.LocalAddr())
		require.NoError(t, err)
		sessions = append(sessions, mess)
	}

	for _, s := range sessions {
		s.Close()
	}

}

func setRTPPortRange(t *testing.T, start, end int) {
	prevStart, prevEnd, prevOffset := RTPPortStart, RTPPortEnd, rtpPortOffset.Load()
	RTPPortStart, RTPPortEnd = start, end
	rtpPortOffset.Store(0)
	t.Cleanup(func() {
		RTPPortStart, RTPPortEnd = prevStart, prevEnd
		rtpPortOffset.Store(prevOffset)
	})
}

func TestMediaPortRangeWrapsAround(t *testing.T) {
	setRTPPortRange(t, 5100, 5105) // RTP ports 5100, 5102, 5104

	sessions := []*MediaSession{}
	for port := 5100; port <= 5104; port += 2 {
		s, err := NewMediaSession(net.IPv4(127, 0, 0, 1), 0)
		require.NoError(t, err)
		require.Equal(t, port, s.Laddr.Port)
		sessions = append(sessions, s)
	}
	t.Cleanup(func() {
		for _, s := range sessions {
			s.Close()
		}
	})

	// Free the first port. Offset now points past the end of the range,
	// so the allocator has to wrap around to find it.
	require.NoError(t, sessions[0].Close())

	s, err := NewMediaSession(net.IPv4(127, 0, 0, 1), 0)
	require.NoError(t, err)
	sessions[0] = s
	assert.Equal(t, 5100, s.Laddr.Port)
}

func TestMediaPortRangeExhausted(t *testing.T) {
	setRTPPortRange(t, 5200, 5204) // odd size: RTP ports 5200, 5202 only

	sessions := []*MediaSession{}
	t.Cleanup(func() {
		for _, s := range sessions {
			s.Close()
		}
	})
	for _, port := range []int{5200, 5202} {
		s, err := NewMediaSession(net.IPv4(127, 0, 0, 1), 0)
		require.NoError(t, err)
		require.Equal(t, port, s.Laddr.Port)
		rtcpPort := s.rtcpConn.LocalAddr().(*net.UDPAddr).Port
		require.LessOrEqual(t, rtcpPort, RTPPortEnd)
		sessions = append(sessions, s)
	}

	_, err := NewMediaSession(net.IPv4(127, 0, 0, 1), 0)
	require.ErrorContains(t, err, "no available ports in range 5200:5204")
}

func TestDTMFEncodeDecode(t *testing.T) {
	// Example payload for DTMF digit '1' with volume 10 and duration 1000
	// Event: 0x01 (DTMF digit '1')
	// E bit: 0x80 (End of Event)
	// Volume: 0x0A (Volume 10)
	// Duration: 0x03E8 (Duration 1000)
	payload := []byte{0x01, 0x8A, 0x03, 0xE8}

	event := DTMFEvent{}
	err := DTMFDecode(payload, &event)
	if err != nil {
		t.Fatalf("Error decoding payload: %v", err)
	}

	if event.Event != 0x01 {
		t.Errorf("Unexpected Event. got: %v, want: %v", event.Event, 0x01)
	}

	if event.EndOfEvent != true {
		t.Errorf("Unexpected EndOfEvent. got: %v, want: %v", event.EndOfEvent, true)
	}

	if event.Volume != 0x0A {
		t.Errorf("Unexpected Volume. got: %v, want: %v", event.Volume, 0x0A)
	}

	if event.Duration != 0x03E8 {
		t.Errorf("Unexpected Duration. got: %v, want: %v", event.Duration, 0x03E8)
	}

	encoded := DTMFEncode(event)
	require.Equal(t, payload, encoded)
}

func TestReadRTCP(t *testing.T) {
	session := &MediaSession{}
	reader, writer := io.Pipe()
	session.rtcpConn = &fakes.UDPConn{
		Reader: reader,
	}

	go func() {
		pkts := []rtcp.Packet{
			&rtcp.SenderReport{},
			&rtcp.ReceiverReport{},
		}
		data, err := rtcp.Marshal(pkts)
		if err != nil {
			return
		}
		writer.Write(data)
	}()
	pkts := make([]rtcp.Packet, 5)
	n, err := session.ReadRTCP(make([]byte, 1600), pkts)
	require.NoError(t, err)
	require.Equal(t, 2, n)
	require.IsType(t, &rtcp.SenderReport{}, pkts[0])
	require.IsType(t, &rtcp.ReceiverReport{}, pkts[1])

}

func TestMediaSessionExternalIP(t *testing.T) {
	m := &MediaSession{
		Laddr:      net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)},
		Mode:       sdp.ModeSendrecv,
		ExternalIP: net.IPv4(1, 1, 1, 1),
	}

	data := m.LocalSDP(false)
	sd := sdp.SessionDescription{}
	err := sdp.Unmarshal(data, &sd)
	require.NoError(t, err)

	connInfo, err := sd.ConnectionInformation()
	require.NoError(t, err)
	assert.NotEmpty(t, connInfo.IP.To4())
	assert.Equal(t, m.ExternalIP.To4(), connInfo.IP.To4())
}

func TestMediaSessionForkPreservesExternalIP(t *testing.T) {
	m := &MediaSession{
		Laddr:      net.UDPAddr{IP: net.IPv4(10, 0, 0, 1)},
		Mode:       sdp.ModeSendrecv,
		ExternalIP: net.IPv4(203, 0, 113, 10),
	}

	fork := m.Fork()
	sd := sdp.SessionDescription{}
	require.NoError(t, sdp.Unmarshal(fork.LocalSDP(false), &sd))

	connInfo, err := sd.ConnectionInformation()
	require.NoError(t, err)
	assert.Equal(t, m.ExternalIP.To4(), connInfo.IP.To4())
}

func TestMediaSessionUpdateCodec(t *testing.T) {
	newM := func() *MediaSession {
		return &MediaSession{
			Codecs: []Codec{
				CodecAudioUlaw, CodecAudioAlaw, CodecTelephoneEvent8000,
			},
		}
	}

	m := newM()
	m.updateRemoteCodecs([]Codec{CodecAudioAlaw, CodecAudioUlaw}, false)
	assert.Equal(t, []Codec{CodecAudioAlaw, CodecAudioUlaw}, m.filterCodecs)

	m = newM()
	m.updateRemoteCodecs([]Codec{CodecAudioAlaw}, false)
	assert.Equal(t, []Codec{CodecAudioAlaw}, m.filterCodecs)

	m = newM()
	m.updateRemoteCodecs([]Codec{}, false)
	assert.Equal(t, []Codec{}, m.filterCodecs)

	m = newM()
	m.updateRemoteCodecs([]Codec{{Name: "NonExisting"}}, false)
	assert.Equal(t, []Codec{}, m.filterCodecs)
}

func TestMediaSessionAMROctetAlignment(t *testing.T) {
	bandwidthEfficient := CodecAudioAMRWB
	bandwidthEfficient.PayloadType = 118
	bandwidthEfficient.FMTP = "octet-align=0"
	octetAligned := bandwidthEfficient
	octetAligned.PayloadType = 119
	octetAligned.FMTP = "octet-align=1"
	sess := &MediaSession{
		Codecs: []Codec{bandwidthEfficient, octetAligned},
		Laddr:  net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 1234},
		Mode:   sdp.ModeSendrecv,
	}
	offer := []byte("v=0\r\no=- 1 1 IN IP4 127.0.0.1\r\ns=-\r\nc=IN IP4 127.0.0.1\r\nt=0 0\r\n" +
		"m=audio 5678 RTP/AVP 98\r\na=rtpmap:98 AMR-WB/16000\r\na=fmtp:98 max-red=0; octet-align = 1\r\na=sendrecv\r\n")
	require.NoError(t, sess.RemoteSDP(offer, false))
	require.Len(t, sess.CommonCodecs(), 1)
	codec := sess.CommonCodecs()[0]
	require.True(t, octetAligned.Matches(codec))
	require.Equal(t, uint8(98), codec.PayloadType)
	require.Contains(t, string(sess.LocalSDP(true)), "a=fmtp:98 octet-align=1\r\n")
}

func TestMediaSessionDynamicOpusPayload(t *testing.T) {
	previousOrder := SDPCodecPreferLocalOrder
	t.Cleanup(func() { SDPCodecPreferLocalOrder = previousOrder })
	for _, tt := range []struct {
		name       string
		localOrder int
		offerer    bool
	}{
		{name: "incoming offer"},
		{name: "incoming offer with local preference", localOrder: 1},
		{name: "answer with different payload", offerer: true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			SDPCodecPreferLocalOrder = tt.localOrder
			sess := &MediaSession{
				Codecs: []Codec{CodecAudioOpus},
				Laddr:  net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 1234},
				Mode:   sdp.ModeSendrecv,
			}
			receivePT := uint8(127)
			if tt.offerer {
				require.Contains(t, string(sess.LocalSDP(false)), "a=rtpmap:96 opus/48000/2")
				receivePT = 96
			}
			offer := "v=0\r\no=- 1 1 IN IP4 127.0.0.1\r\ns=-\r\nc=IN IP4 127.0.0.1\r\nt=0 0\r\nm=audio 5678 RTP/AVP 127\r\na=rtpmap:127 OPUS/48000/2\r\na=fmtp:127 useinbandfec=1; minptime=10\r\na=sendrecv\r\n"
			require.NoError(t, sess.RemoteSDP([]byte(offer), tt.offerer))
			require.Equal(t, uint8(127), CodecAudioFromSession(sess).PayloadType)
			requireCodecsEqual(t, []Codec{CodecAudioOpus}, sess.Codecs)
			require.Equal(t, receivePT, sess.CommonCodecs()[0].PayloadTypeRecv())
			require.Equal(t, "useinbandfec=1; minptime=10", sess.CommonCodecs()[0].FMTP)
			if !tt.offerer {
				answer := string(sess.LocalSDP(true))
				require.Contains(t, answer, "m=audio 1234 RTP/AVP 127\r\n")
				require.Contains(t, answer, "a=rtpmap:127 opus/48000/2\r\n")
				require.Contains(t, answer, "a=fmtp:127 useinbandfec=1; minptime=10\r\n")
			} else {
				require.Contains(t, string(sess.LocalSDP(false)), "a=rtpmap:96 opus/48000/2\r\n")
			}

			var wire bytes.Buffer
			sess.rtpConn = &fakes.UDPConn{Reader: &wire, Writers: map[string]io.Writer{sess.Raddr.String(): &wire}}
			rtpSess := NewRTPSession(sess)
			t.Cleanup(rtpSess.rtcpTicker.Stop)
			writer := NewRTPPacketWriterSession(rtpSess)
			t.Cleanup(writer.clockTicker.Stop)
			payload := []byte{0xf8, 0xff, 0xfe} // Opus silence frame.
			_, err := writer.Write(payload)
			require.NoError(t, err)
			pkt := rtp.Packet{}
			require.NoError(t, pkt.Unmarshal(wire.Bytes()))
			require.Equal(t, uint8(127), pkt.PayloadType)
			require.Equal(t, uint32(48000), rtpSess.WriteStats().sampleRate)

			pkt.PayloadType = receivePT
			incoming, err := pkt.Marshal()
			require.NoError(t, err)
			wire.Reset()
			wire.Write(incoming)
			_, err = rtpSess.ReadRTP(make([]byte, RTPBufSize), &pkt)
			require.NoError(t, err)
			require.Equal(t, payload, pkt.Payload)
			require.Equal(t, uint32(48000), rtpSess.ReadStats().SampleRate)
		})
	}
}

func TestMediaSessionUpdateSDP(t *testing.T) {
	sd := `v=0
o=- 3948988145 3948988145 IN IP4 192.168.178.54
s=Sip Go Media
c=IN IP4 192.168.178.54
t=0 0
m=audio 34391 RTP/AVP 0 8 96 101
a=rtpmap:0 PCMU/8000
a=rtpmap:8 PCMA/8000
a=rtpmap:96 opus/48000/2
a=rtpmap:101 telephone-event/8000
a=fmtp:101 0-16
a=ptime:20
a=maxptime:20
a=sendrecv`

	m := MediaSession{
		Codecs: []Codec{
			CodecAudioAlaw, CodecAudioUlaw, CodecAudioOpus, CodecTelephoneEvent8000,
		},
		Laddr: net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 1234},
		Mode:  "sendrecv",
	}
	require.NoError(t, m.Init())
	err := m.RemoteSDP([]byte(sd), false)
	require.NoError(t, err)

	wantEvent := CodecTelephoneEvent8000
	wantEvent.FMTP = "0-16"
	requireCodecsEqual(t, []Codec{CodecAudioUlaw, CodecAudioAlaw, CodecAudioOpus, wantEvent}, m.filterCodecs)

	lsdp := m.LocalSDP(true)
	lsd := sdp.SessionDescription{}
	sdp.Unmarshal(lsdp, &lsd)

	// Check that order is preserved from offerrer
	assert.Equal(t, "audio 1234 RTP/AVP 0 8 96 101", lsd.Value("m"))

	// Test forking
	{
		sd = `v=0
o=- 3948988145 3948988145 IN IP4 192.168.178.54
s=Sip Go Media
c=IN IP4 192.168.178.54
t=0 0
m=audio 34391 RTP/AVP 0 96 101
a=rtpmap:0 PCMU/8000
a=rtpmap:96 opus/48000/2
a=rtpmap:101 telephone-event/8000
a=fmtp:101 0-16
a=ptime:20
a=maxptime:20
a=sendrecv`

		m = *m.Fork()
		err = m.RemoteSDP([]byte(sd), false)
		require.NoError(t, err)

		requireCodecsEqual(t, []Codec{CodecAudioUlaw, CodecAudioOpus, wantEvent}, m.filterCodecs)
	}
}

func TestMediaNegotiaton(t *testing.T) {
	t.Run("UnsupportedRTPProfile", func(t *testing.T) {
		sd := `v=0
o=- 3948988145 3948988145 IN IP4 192.168.178.54
s=Sip Go Media
c=IN IP4 192.168.178.54
t=0 0
m=audio 34391 RTP/UNKNOWN 0 8
a=sendrecv`

		m := MediaSession{
			Codecs: []Codec{
				CodecAudioAlaw, CodecAudioUlaw, CodecAudioOpus, CodecTelephoneEvent8000,
			},
			Laddr: net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 1234},
			Mode:  "sendrecv",
		}
		err := m.RemoteSDP([]byte(sd), false)
		require.Error(t, err)
		require.Contains(t, err.Error(), "unsupported media description protocol")
	})

	t.Run("ValidRTPSDP", func(t *testing.T) {
		sd := `v=0
o=- 3948988145 3948988145 IN IP4 192.168.178.54
s=Sip Go Media
c=IN IP4 192.168.178.54
t=0 0
m=audio 34391 RTP/AVP 0 8
a=sendrecv`

		m := MediaSession{
			Codecs: []Codec{
				CodecAudioAlaw, CodecAudioUlaw, CodecAudioOpus, CodecTelephoneEvent8000,
			},
			Laddr: net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 1234},
			Mode:  "sendrecv",
		}
		err := m.RemoteSDP([]byte(sd), false)
		require.NoError(t, err)
	})

	t.Run("SecuredWithoutCrypto", func(t *testing.T) {
		sd := `v=0
o=- 3948988145 3948988145 IN IP4 192.168.178.54
s=Sip Go Media
c=IN IP4 192.168.178.54
t=0 0
m=audio 34391 RTP/SAVP 0 8
a=sendrecv`

		m := MediaSession{
			Codecs: []Codec{
				CodecAudioAlaw, CodecAudioUlaw, CodecAudioOpus, CodecTelephoneEvent8000,
			},
			Laddr:     net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 1234},
			Mode:      "sendrecv",
			SecureRTP: 1,
			SRTPAlg:   SRTPProfileAes128CmHmacSha1_80,
		}
		err := m.RemoteSDP([]byte(sd), false)
		require.Error(t, err)
		require.Contains(t, err.Error(), "remote requested secure RTP, but no context is created")
	})

	t.Run("Secured", func(t *testing.T) {
		sd := `v=0
o=- 3948988145 3948988145 IN IP4 192.168.178.54
s=Sip Go Media
c=IN IP4 192.168.178.54
t=0 0
m=audio 34391 RTP/SAVP 0 8
a=crypto:1 AES_CM_128_HMAC_SHA1_80 inline:8Dlz/SyzlAKCZwH49w5DX8S4pDa7Lw0n3LTI4t6Z
a=sendrecv`

		m := MediaSession{
			Codecs: []Codec{
				CodecAudioAlaw, CodecAudioUlaw, CodecAudioOpus, CodecTelephoneEvent8000,
			},
			Laddr:     net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 1234},
			Mode:      "sendrecv",
			SecureRTP: 1,
			SRTPAlg:   SRTPProfileAes128CmHmacSha1_80,
		}
		err := m.RemoteSDP([]byte(sd), false)
		require.NoError(t, err)
	})

}

func TestRemoteSDP_SAVPOfferMirroredWhenSAVPDisabled(t *testing.T) {
	// When RTPProfileSAVPDisable is true (opportunistic mode) and the remote
	// offers RTP/SAVP, the answer must still use RTP/SAVP per RFC 3264.
	old := RTPProfileSAVPDisable
	RTPProfileSAVPDisable = true
	t.Cleanup(func() { RTPProfileSAVPDisable = old })

	offer := `v=0
o=- 3948988145 3948988145 IN IP4 192.168.178.54
s=Sip Go Media
c=IN IP4 192.168.178.54
t=0 0
m=audio 25380 RTP/SAVP 0 8
a=crypto:1 AES_CM_128_HMAC_SHA1_80 inline:8Dlz/SyzlAKCZwH49w5DX8S4pDa7Lw0n3LTI4t6Z
a=sendrecv`

	m := MediaSession{
		Codecs:    []Codec{CodecAudioAlaw, CodecAudioUlaw},
		Laddr:     net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)},
		Mode:      "sendrecv",
		SecureRTP: 1,
		SRTPAlg:   SRTPProfileAes128CmHmacSha1_80,
	}
	require.NoError(t, m.Init())

	err := m.RemoteSDP([]byte(offer), false)
	require.NoError(t, err)

	answer := string(m.LocalSDP(true))
	assert.Contains(t, answer, "RTP/SAVP", "answer must mirror RTP/SAVP from offer when RTPProfileSAVPDisable is true")
	assert.NotRegexp(t, `m=audio \d+ RTP/AVP `, answer, "answer must not downgrade to RTP/AVP when offer is RTP/SAVP")
}

func TestRemoteSDP_AVPOfferStaysAVPWhenSAVPDisabled(t *testing.T) {
	// When RTPProfileSAVPDisable is true and the remote offers RTP/AVP,
	// the answer should use RTP/AVP (opportunistic: don't require SRTP).
	old := RTPProfileSAVPDisable
	RTPProfileSAVPDisable = true
	t.Cleanup(func() { RTPProfileSAVPDisable = old })

	offer := `v=0
o=- 3948988145 3948988145 IN IP4 192.168.178.54
s=Sip Go Media
c=IN IP4 192.168.178.54
t=0 0
m=audio 25380 RTP/AVP 0 8
a=sendrecv`

	m := MediaSession{
		Codecs:    []Codec{CodecAudioAlaw, CodecAudioUlaw},
		Laddr:     net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)},
		Mode:      "sendrecv",
		SecureRTP: 1,
		SRTPAlg:   SRTPProfileAes128CmHmacSha1_80,
	}
	require.NoError(t, m.Init())

	err := m.RemoteSDP([]byte(offer), false)
	require.NoError(t, err)

	answer := string(m.LocalSDP(true))
	assert.Regexp(t, `m=audio \d+ RTP/AVP `, answer, "answer should stay RTP/AVP when offer is RTP/AVP and SAVP is disabled")
}

func TestMediaSRTP(t *testing.T) {
	m1 := MediaSession{
		Laddr:     net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)},
		Codecs:    []Codec{CodecAudioAlaw},
		SecureRTP: 1,
		SRTPAlg:   SRTPProfileAes128CmHmacSha1_80,
		Mode:      sdp.ModeSendrecv,
	}
	require.NoError(t, m1.Init())

	m2 := MediaSession{
		Laddr:     net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)},
		Codecs:    []Codec{CodecAudioAlaw},
		SecureRTP: 1,
		SRTPAlg:   SRTPProfileAes128CmHmacSha1_80,
		Mode:      sdp.ModeSendrecv,
	}
	require.NoError(t, m2.Init())

	err := m1.RemoteSDP(m2.LocalSDP(false), false)
	require.NoError(t, err)
	err = m2.RemoteSDP(m1.LocalSDP(true), true)
	require.NoError(t, err)

	require.NotNil(t, m1.remoteCtxSRTP)
	require.NotNil(t, m1.localCtxSRTP)
	require.NotNil(t, m2.remoteCtxSRTP)
	require.NotNil(t, m2.localCtxSRTP)

	pkt := &rtp.Packet{
		Header: rtp.Header{
			Version:        2,
			PayloadType:    96,
			SequenceNumber: 1234,
			Timestamp:      56789,
			SSRC:           0xdeadbeef,
		},
		Payload: []byte("Hello SRTP!"),
	}
	// Test m1 -> m2 Read
	{
		err = m1.WriteRTP(pkt)
		require.NoError(t, err)

		rPkt := rtp.Packet{}
		m2.ReadRTP(make([]byte, 1500), &rPkt)

		assert.Equal(t, pkt.Payload, rPkt.Payload)
	}

	// Test m2 -> m1 Read
	{
		err = m2.WriteRTP(pkt)
		require.NoError(t, err)

		rPkt := rtp.Packet{}
		m1.ReadRTP(make([]byte, 1500), &rPkt)

		assert.Equal(t, pkt.Payload, rPkt.Payload)
	}
}

func TestMediaSRTPRemoteKeyLifetime(t *testing.T) {
	oldPortStart, oldPortEnd := RTPPortStart, RTPPortEnd
	RTPPortStart, RTPPortEnd = 0, 0
	t.Cleanup(func() {
		RTPPortStart, RTPPortEnd = oldPortStart, oldPortEnd
	})

	m1 := MediaSession{
		Laddr:     net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)},
		Codecs:    []Codec{CodecAudioAlaw},
		SecureRTP: 1,
		SRTPAlg:   SRTPProfileAes128CmHmacSha1_80,
		Mode:      sdp.ModeSendrecv,
	}
	require.NoError(t, m1.Init())
	t.Cleanup(func() { require.NoError(t, m1.Close()) })

	m2 := MediaSession{
		Laddr:     net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)},
		Codecs:    []Codec{CodecAudioAlaw},
		SecureRTP: 1,
		SRTPAlg:   SRTPProfileAes128CmHmacSha1_80,
		Mode:      sdp.ModeSendrecv,
	}
	require.NoError(t, m2.Init())
	t.Cleanup(func() { require.NoError(t, m2.Close()) })

	offer := strings.Split(string(m1.LocalSDP(false)), "\r\n")
	foundCrypto := false
	for i := range offer {
		if strings.HasPrefix(offer[i], "a=crypto:") {
			offer[i] += "|2"
			foundCrypto = true
			break
		}
	}
	require.True(t, foundCrypto)
	require.NoError(t, m2.RemoteSDP([]byte(strings.Join(offer, "\r\n")), false))
	require.NoError(t, m1.RemoteSDP(m2.LocalSDP(true), true))

	require.Equal(t, uint64(2), m2.remoteCtxSRTP.currentPolicy.rtpLimit)
	require.Equal(t, uint64(2), m2.remoteCtxSRTP.currentPolicy.rtcpLimit)
	require.NoError(t, m2.rtpConn.SetReadDeadline(time.Now().Add(time.Second)))
	require.NoError(t, m2.rtcpConn.SetReadDeadline(time.Now().Add(time.Second)))

	pkt := &rtp.Packet{
		Header: rtp.Header{
			Version:        2,
			PayloadType:    8,
			SequenceNumber: 1,
			Timestamp:      160,
			SSRC:           0xdeadbeef,
		},
		Payload: []byte("SRTP lifetime"),
	}
	require.NoError(t, m1.WriteRTP(pkt))
	require.NoError(t, m1.WriteRTP(pkt))
	receivedRTP := rtp.Packet{}
	_, err := m2.ReadRTP(make([]byte, RTPBufSize), &receivedRTP)
	require.NoError(t, err)
	assert.Equal(t, pkt.Payload, receivedRTP.Payload)

	pkt.SequenceNumber++
	pkt.Timestamp += 160
	require.NoError(t, m1.WriteRTP(pkt))
	_, err = m2.ReadRTP(make([]byte, RTPBufSize), &receivedRTP)
	require.NoError(t, err)
	require.Equal(t, pkt.SequenceNumber, receivedRTP.SequenceNumber)

	pkt.SequenceNumber++
	pkt.Timestamp += 160
	require.NoError(t, m1.WriteRTP(pkt))
	_, err = m2.ReadRTP(make([]byte, RTPBufSize), &receivedRTP)
	require.ErrorIs(t, err, ErrSRTPKeyLifetimeExceeded)
	require.ErrorContains(t, err, "RTP after 2 packets")

	report := &rtcp.SenderReport{SSRC: 0xdeadbeef}
	rawReport, err := report.Marshal()
	require.NoError(t, err)
	wireReport, err := m1.localCtxSRTP.EncryptRTCP(nil, rawReport, nil)
	require.NoError(t, err)
	for range 2 {
		_, err = m1.WriteRTCPRaw(wireReport)
		require.NoError(t, err)
	}
	receivedRTCP := make([]rtcp.Packet, 1)
	n, err := m2.ReadRTCP(make([]byte, RTPBufSize), receivedRTCP)
	require.NoError(t, err)
	require.Equal(t, 1, n)

	require.NoError(t, m1.WriteRTCP(report))
	n, err = m2.ReadRTCP(make([]byte, RTPBufSize), receivedRTCP)
	require.NoError(t, err)
	require.Equal(t, 1, n)

	require.NoError(t, m1.WriteRTCP(report))
	_, err = m2.ReadRTCP(make([]byte, RTPBufSize), receivedRTCP)
	require.ErrorIs(t, err, ErrSRTPKeyLifetimeExceeded)
	require.ErrorContains(t, err, "RTCP after 2 packets")
}

func TestMediaSRTPReadSkipsReplays(t *testing.T) {
	peer := MediaSession{
		Laddr:  net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 4000},
		Codecs: []Codec{CodecAudioAlaw}, Mode: sdp.ModeSendrecv,
		SecureRTP: 1, SRTPAlg: SRTPProfileAes128CmHmacSha1_80,
	}
	receiver := MediaSession{
		Codecs: peer.Codecs, Mode: peer.Mode,
		SecureRTP: peer.SecureRTP, SRTPAlg: peer.SRTPAlg,
	}
	require.NoError(t, receiver.RemoteSDP(peer.LocalSDP(false), false))
	withReplay := func(first, second []byte) *fakes.UDPConn {
		return &fakes.UDPConn{
			RAddr:  receiver.Raddr,
			Reader: io.MultiReader(bytes.NewReader(first), bytes.NewReader(first), bytes.NewReader(second)),
		}
	}

	t.Run("RTP", func(t *testing.T) {
		encrypt := func(sequence uint16) []byte {
			pkt := rtp.Packet{Header: rtp.Header{Version: 2, PayloadType: 8, SequenceNumber: sequence, SSRC: 42}, Payload: []byte("audio")}
			raw, err := pkt.Marshal()
			require.NoError(t, err)
			wire, err := peer.localCtxSRTP.EncryptRTP(nil, raw, nil)
			require.NoError(t, err)
			return wire
		}
		receiver.rtpConn = withReplay(encrypt(1), encrypt(2))
		buf, pkt := make([]byte, RTPBufSize), &rtp.Packet{}
		for _, sequence := range []uint16{1, 2} {
			_, err := receiver.ReadRTP(buf, pkt)
			require.NoError(t, err)
			require.Equal(t, sequence, pkt.SequenceNumber)
		}
	})

	t.Run("RTCP", func(t *testing.T) {
		encrypt := func(count uint32) []byte {
			raw, err := (&rtcp.SenderReport{SSRC: 42, PacketCount: count}).Marshal()
			require.NoError(t, err)
			wire, err := peer.localCtxSRTP.EncryptRTCP(nil, raw, nil)
			require.NoError(t, err)
			return wire
		}
		receiver.rtcpConn = withReplay(encrypt(1), encrypt(2))
		buf, pkts := make([]byte, RTPBufSize), make([]rtcp.Packet, 1)
		for _, count := range []uint32{1, 2} {
			n, err := receiver.ReadRTCP(buf, pkts)
			require.NoError(t, err)
			require.Equal(t, 1, n)
			require.Equal(t, count, pkts[0].(*rtcp.SenderReport).PacketCount)
		}
	})
}

func TestMediaSessionRTPSymetric(t *testing.T) {
	session := &MediaSession{
		Raddr:  net.UDPAddr{IP: net.IPv4(127, 1, 1, 1), Port: 1234},
		RTPNAT: 1,
	}
	reader, writer := io.Pipe()
	session.rtpConn = &fakes.UDPConn{
		RAddr:  net.UDPAddr{IP: net.IPv4(127, 2, 2, 2), Port: 4321},
		Reader: reader,
		Writers: map[string]io.Writer{
			"127.2.2.2:4321": bytes.NewBuffer([]byte{}),
		},
	}

	go func() {
		var seq uint16 = 0
		for ; seq < 4; seq++ {
			pkt := rtp.Packet{
				Header: rtp.Header{
					Version:        2,
					SequenceNumber: seq,
				},
			}
			data, err := pkt.Marshal()
			if err != nil {
				return
			}
			writer.Write(data)
		}
	}()

	// Writing should fail as new IP is not learned yet
	err := session.WriteRTP(&rtp.Packet{Header: rtp.Header{}, Payload: []byte{}})
	require.Error(t, err) // No writer

	pkt := rtp.Packet{}
	_, err = session.ReadRTP(make([]byte, 1600), &pkt)
	require.NoError(t, err)

	assert.Equal(t, &net.UDPAddr{IP: net.IPv4(127, 2, 2, 2), Port: 4321}, session.learnedRTPFrom.Load())
	// Writing should be successfull
	err = session.WriteRTP(&rtp.Packet{Header: rtp.Header{}, Payload: []byte{}})
	require.NoError(t, err)
	rtpLen := session.rtpConn.(*fakes.UDPConn).Writers["127.2.2.2:4321"].(*bytes.Buffer).Len()
	assert.Greater(t, rtpLen, 0)
}

func TestMediaSessionSDESRefresh(t *testing.T) {
	newSession := func() *MediaSession {
		return &MediaSession{
			Laddr:  net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 4000},
			Codecs: []Codec{CodecAudioAlaw}, Mode: sdp.ModeSendrecv,
			SecureRTP: 1, SRTPAlg: SRTPProfileAes128CmHmacSha1_80,
		}
	}
	t.Run("repeated local SDP", func(t *testing.T) {
		m := newSession()
		first := m.LocalSDP(false)
		ctx := m.localCtxSRTP
		second := m.LocalSDP(false)
		require.Same(t, ctx, m.localCtxSRTP, "SDP generation must not reset the send context")
		cryptoLine := func(body []byte) string {
			for _, line := range bytes.Split(body, []byte("\r\n")) {
				if bytes.HasPrefix(line, []byte("a=crypto:")) {
					return string(line)
				}
			}
			t.Fatal("missing crypto attribute")
			return ""
		}
		require.Equal(t, cryptoLine(first), cryptoLine(second))
	})
	t.Run("fork preserves rollover state", func(t *testing.T) {
		peer, m := newSession(), newSession()
		offer := peer.LocalSDP(false)
		require.NoError(t, m.RemoteSDP(offer, false))
		m.LocalSDP(true)
		packet := &rtp.Packet{Header: rtp.Header{Version: 2, PayloadType: 8, SSRC: 42, SequenceNumber: 65535}, Payload: []byte("audio")}
		decrypt := func(receiver *MediaSession) {
			raw, err := packet.Marshal()
			require.NoError(t, err)
			encrypted, err := peer.localCtxSRTP.EncryptRTP(nil, raw, nil)
			require.NoError(t, err)
			plain, err := receiver.remoteCtxSRTP.DecryptRTP(nil, encrypted, nil)
			require.NoError(t, err)
			require.Equal(t, raw, plain)
		}
		decrypt(m)
		fork := m.Fork()
		require.Equal(t, 1, fork.SecureRTP)
		require.Equal(t, m.SRTPAlg, fork.SRTPAlg)
		require.NoError(t, fork.RemoteSDP(offer, false))
		fork.LocalSDP(true)
		require.Same(t, m.localCtxSRTP, fork.localCtxSRTP)
		require.Same(t, m.remoteCtxSRTP, fork.remoteCtxSRTP)
		packet.SequenceNumber = 0
		decrypt(fork)
	})
}

func TestMediaSessionSDESRekey(t *testing.T) {
	newSession := func() *MediaSession {
		return &MediaSession{
			Laddr:  net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 4000},
			Codecs: []Codec{CodecAudioAlaw}, Mode: sdp.ModeSendrecv,
			SecureRTP: 1, SRTPAlg: SRTPProfileAes128CmHmacSha1_80,
		}
	}
	peer, receiver := newSession(), newSession()
	offer := peer.LocalSDP(false)
	require.NoError(t, receiver.RemoteSDP(offer, false))
	packet := func(sender *MediaSession, sequence uint16) ([]byte, []byte) {
		p := rtp.Packet{Header: rtp.Header{Version: 2, PayloadType: 8, SSRC: 42, SequenceNumber: sequence}, Payload: []byte("audio")}
		raw, err := p.Marshal()
		require.NoError(t, err)
		encrypted, err := sender.localCtxSRTP.EncryptRTP(nil, raw, nil)
		require.NoError(t, err)
		return raw, encrypted
	}
	check := func(sender *MediaSession, sequence uint16) {
		raw, encrypted := packet(sender, sequence)
		decrypted, err := receiver.remoteCtxSRTP.DecryptRTP(encrypted, encrypted, nil)
		require.NoError(t, err)
		require.Equal(t, raw, decrypted)
	}
	check(peer, 65535)
	next := newSession()
	fork := receiver.Fork()
	require.NoError(t, fork.RemoteSDP(next.LocalSDP(false), false))
	require.Same(t, receiver.remoteCtxSRTP, fork.remoteCtxSRTP)
	check(next, 10)
	check(peer, 0)

	// Consecutive offers must not discard the last key that actually carried media.
	pending, latest := newSession(), newSession()
	refresh := fork.Fork()
	require.NoError(t, refresh.RemoteSDP(pending.LocalSDP(false), false))
	refresh = refresh.Fork()
	require.NoError(t, refresh.RemoteSDP(latest.LocalSDP(false), false))
	check(next, 11)
	check(latest, 20)

	receiver.remoteCtxSRTP.mu.Lock()
	receiver.remoteCtxSRTP.previousUntil = time.Now().Add(-time.Second)
	receiver.remoteCtxSRTP.mu.Unlock()
	_, encrypted := packet(next, 12)
	_, err := receiver.remoteCtxSRTP.DecryptRTP(nil, encrypted, nil)
	require.Error(t, err, "the previous key must expire after the grace period")
	check(latest, 21)

	retired := refresh.Fork()
	require.ErrorContains(t, retired.RemoteSDP(next.LocalSDP(false), false), "already retired")
	require.Nil(t, receiver.remoteCtxSRTP.pending)

	rejected := refresh.Fork()
	require.Error(t, rejected.RemoteSDP(bytes.ReplaceAll(offer, []byte("inline:"), []byte("inline:!")), false))
	check(latest, 22)
	noCrypto := receiver.Fork()
	lines := bytes.Split(offer, []byte("\r\n"))
	filtered := lines[:0]
	for _, line := range lines {
		if !bytes.HasPrefix(line, []byte("a=crypto:")) {
			filtered = append(filtered, line)
		}
	}
	require.Error(t, noCrypto.RemoteSDP(bytes.ReplaceAll(bytes.Join(filtered, []byte("\r\n")), []byte("RTP/SAVP"), []byte("RTP/AVP")), false))
	check(latest, 23)

	addressChange := refresh.Fork()
	previousAddr := addressChange.Raddr.String()
	require.Error(t, addressChange.RemoteSDP(bytes.ReplaceAll(latest.LocalSDP(false), []byte("m=audio 4000"), []byte("m=audio 4002")), false))
	require.Equal(t, previousAddr, addressChange.Raddr.String())
	check(latest, 24)
	require.NoError(t, addressChange.RemoteSDP(bytes.ReplaceAll(pending.LocalSDP(false), []byte("m=audio 4000"), []byte("m=audio 4002")), false))
	require.Equal(t, 4002, addressChange.Raddr.Port)
	check(pending, 30)

	// The same shared receive state also decrypts SRTCP after rekeying.
	rawRTCP, err := (&rtcp.SenderReport{SSRC: 42}).Marshal()
	require.NoError(t, err)
	encryptedRTCP, err := pending.localCtxSRTP.EncryptRTCP(nil, rawRTCP, nil)
	require.NoError(t, err)
	decryptedRTCP, err := receiver.remoteCtxSRTP.DecryptRTCP(nil, encryptedRTCP, nil)
	require.NoError(t, err)
	require.Equal(t, rawRTCP, decryptedRTCP)
}

func TestSRTPReceiverConcurrentReads(t *testing.T) {
	key, salt := bytes.Repeat([]byte{1}, 16), bytes.Repeat([]byte{2}, 14)
	sender, err := srtp.CreateContext(key, salt, srtp.ProtectionProfileAes128CmHmacSha1_80)
	require.NoError(t, err)
	ctx, err := srtp.CreateContext(key, salt, srtp.ProtectionProfileAes128CmHmacSha1_80)
	require.NoError(t, err)
	receiver := newSRTPReceiver(ctx)
	raw, err := (&rtp.Packet{Header: rtp.Header{Version: 2, PayloadType: 8, SSRC: 42}, Payload: []byte("audio")}).Marshal()
	require.NoError(t, err)
	encryptedRTP, err := sender.EncryptRTP(nil, raw, nil)
	require.NoError(t, err)
	raw, err = (&rtcp.SenderReport{SSRC: 42}).Marshal()
	require.NoError(t, err)
	encryptedRTCP, err := sender.EncryptRTCP(nil, raw, nil)
	require.NoError(t, err)
	results := make(chan error, 2)
	go func() {
		for i := 0; i < 100; i++ {
			if _, err := receiver.DecryptRTP(nil, encryptedRTP, nil); err != nil {
				results <- err
				return
			}
		}
		results <- nil
	}()
	go func() {
		for i := 0; i < 100; i++ {
			if _, err := receiver.DecryptRTCP(nil, encryptedRTCP, nil); err != nil {
				results <- err
				return
			}
		}
		results <- nil
	}()
	require.NoError(t, <-results)
	require.NoError(t, <-results)
}

func TestMediaSessionSDESUnusedRekey(t *testing.T) {
	newSession := func() *MediaSession {
		return &MediaSession{
			Laddr:  net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 4000},
			Codecs: []Codec{CodecAudioAlaw}, Mode: sdp.ModeSendrecv,
			SecureRTP: 1, SRTPAlg: SRTPProfileAes128CmHmacSha1_80,
		}
	}
	peer, next, session := newSession(), newSession(), newSession()
	require.NoError(t, session.RemoteSDP(peer.LocalSDP(false), false))
	receiver := session.remoteCtxSRTP
	active := receiver.current
	rtpRoundTrip := func(sender *MediaSession, sequence uint16) {
		raw, err := (&rtp.Packet{Header: rtp.Header{Version: 2, PayloadType: 8, SSRC: 42, SequenceNumber: sequence}, Payload: []byte("audio")}).Marshal()
		require.NoError(t, err)
		encrypted, err := sender.localCtxSRTP.EncryptRTP(nil, raw, nil)
		require.NoError(t, err)
		plain, err := receiver.DecryptRTP(encrypted, encrypted, nil)
		require.NoError(t, err)
		require.Equal(t, raw, plain)
	}
	rtcpRoundTrip := func(sender *MediaSession) {
		raw, err := (&rtcp.SenderReport{SSRC: 42}).Marshal()
		require.NoError(t, err)
		encrypted, err := sender.localCtxSRTP.EncryptRTCP(nil, raw, nil)
		require.NoError(t, err)
		plain, err := receiver.DecryptRTCP(encrypted, encrypted, nil)
		require.NoError(t, err)
		require.Equal(t, raw, plain)
	}
	rtpRoundTrip(peer, 65535)
	candidateOffer := next.LocalSDP(false)
	discarded := session.Fork()
	require.NoError(t, discarded.RemoteSDP(candidateOffer, false))
	require.Same(t, active, receiver.current, "an uncommitted offer must not replace the active key")
	require.NotNil(t, receiver.pending)
	rtpRoundTrip(peer, 0)
	rtcpRoundTrip(peer)

	// The abandoned candidate expires without discarding the working key.
	receiver.mu.Lock()
	receiver.pendingUntil = time.Now().Add(-time.Second)
	receiver.mu.Unlock()
	rtpRoundTrip(peer, 1)
	rtcpRoundTrip(peer)
	require.Nil(t, receiver.pending)
	require.Nil(t, receiver.previous)
	require.Same(t, active, receiver.current)
	attempts := 0
	_, err := receiver.decrypt(nil, func(ctx *srtp.Context, data []byte) ([]byte, error) {
		attempts++
		require.Same(t, active, ctx)
		return data, nil
	})
	require.NoError(t, err)
	require.Equal(t, 1, attempts)

	// The same offer can be retried after its unused candidate expires.
	require.NoError(t, discarded.RemoteSDP(candidateOffer, false))
	require.NotNil(t, receiver.pending)
	rtpRoundTrip(next, 10)
	require.Nil(t, receiver.pending)
	require.Same(t, active, receiver.previous)
	rtcpRoundTrip(next)
	rtpRoundTrip(peer, 2)
}

func TestMediaSessionFormatParameterDefaults(t *testing.T) {
	for _, explicit := range []bool{false, true} {
		codecs := []Codec{CodecAudioOpus, CodecTelephoneEvent8000}
		wantOpus, wantEvents := "useinbandfec=0", "0-16"
		if explicit {
			wantOpus, wantEvents = "useinbandfec=1; stereo=1", "0-15"
			codecs[0].FMTP, codecs[1].FMTP = wantOpus, wantEvents
		}
		codecs[0].PayloadType = 127
		codecs[1].PayloadType = 126
		sess := &MediaSession{Codecs: codecs, Laddr: net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 1234}, Mode: sdp.ModeSendrecv}
		body := string(sess.LocalSDP(false))
		require.Contains(t, body, "a=fmtp:127 "+wantOpus+"\r\n")
		require.Contains(t, body, "a=fmtp:126 "+wantEvents+"\r\n")
		require.Equal(t, 2, strings.Count(body, "a=fmtp:"))
	}
}

func TestMediaSessionReadRTPInactivity(t *testing.T) {
	previous := RTPInactivityDuration
	RTPInactivityDuration = 20 * time.Millisecond
	t.Cleanup(func() { RTPInactivityDuration = previous })

	conn, err := net.ListenUDP("udp", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	require.NoError(t, err)
	t.Cleanup(func() { conn.Close() })

	session := &MediaSession{rtpConn: conn}
	require.NoError(t, session.StartRTP(1))

	watchdog := time.AfterFunc(time.Second, func() { conn.Close() })
	defer watchdog.Stop()
	_, err = session.ReadRTP(make([]byte, RTPBufSize), &rtp.Packet{})
	require.ErrorIs(t, err, ErrRTPInactivity, "an idle RTP read should expire before the watchdog closes the socket")
	require.ErrorIs(t, err, os.ErrDeadlineExceeded)
}
