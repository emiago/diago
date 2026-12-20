// SPDX-License-Identifier: MPL-2.0
// SPDX-FileCopyrightText: Copyright (c) 2026, Emir Aganovic

package media

import (
	"net"
	"testing"

	"github.com/pion/rtcp"
	"github.com/pion/rtp"
	"github.com/pion/transport/v5/packetio"
	"github.com/stretchr/testify/require"
)

func BenchmarkWebRTCMuxEndpointReadFrom(b *testing.B) {
	packet := &rtp.Packet{
		Header:  rtp.Header{Version: 2, PayloadType: CodecAudioUlaw.PayloadType, SSRC: 1},
		Payload: make([]byte, 160),
	}
	rtpPacket, err := packet.Marshal()
	require.NoError(b, err)
	rtcpPacket, err := rtcp.Marshal([]rtcp.Packet{
		&rtcp.SenderReport{SSRC: 1},
		rtcp.NewCNAMESourceDescription(1, "diago"),
	})
	require.NoError(b, err)

	for _, tc := range []struct {
		name   string
		packet []byte
	}{
		{name: "RTP", packet: rtpPacket},
		{name: "RTCP", packet: rtcpPacket},
	} {
		b.Run(tc.name, func(b *testing.B) {
			// The in-memory connection supplies a peer address for ReadFrom.
			conn, peer := net.Pipe()
			defer conn.Close()
			defer peer.Close()
			endpoint := &webRTCMuxEndpoint{conn: conn, buffer: packetio.NewBuffer()}
			defer endpoint.Close()
			buf := make([]byte, RTPBufSize)

			b.ReportAllocs()
			b.SetBytes(int64(len(tc.packet)))
			const batchSize = 512
			queued := 0
			for b.Loop() {
				if queued == 0 {
					b.StopTimer()
					for range batchSize {
						if _, err := endpoint.buffer.Write(tc.packet, nil); err != nil {
							b.Fatal(err)
						}
					}
					queued = batchSize
					b.StartTimer()
				}
				if n, _, err := endpoint.ReadFrom(buf); n != len(tc.packet) || err != nil {
					b.Fatalf("ReadFrom returned %d bytes, want %d, error %v", n, len(tc.packet), err)
				}
				queued--
			}
		})
	}
}
