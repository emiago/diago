// SPDX-License-Identifier: MPL-2.0
// SPDX-FileCopyrightText: Copyright (c) 2026, Emir Aganovic

package media

import (
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestCodecFMTPMatcher(t *testing.T) {
	t.Run("AMR defaults to bandwidth-efficient packing", func(t *testing.T) {
		remote := Codec{Name: "AMR", SampleRate: 8000, NumChannels: 1, FMTP: "mode-set=0,3; octet-align=0"}
		require.True(t, CodecAudioAMR.Matches(remote))
		remote.FMTP = "octet-align=1"
		require.False(t, CodecAudioAMR.Matches(remote))
	})
	t.Run("G729 defaults to Annex B enabled", func(t *testing.T) {
		remote := Codec{Name: "G729", SampleRate: 8000, NumChannels: 1, FMTP: "annexb=yes"}
		require.True(t, CodecAudioG729.Matches(remote))
		remote.FMTP = "annexb=no"
		require.False(t, CodecAudioG729.Matches(remote))
	})
	t.Run("FMTP requires a callback", func(t *testing.T) {
		left := Codec{Name: "x-framed", FMTP: "framing=a"}
		right := left
		require.False(t, left.Matches(right))
		left.FMTP, right.FMTP = "", ""
		require.True(t, left.Matches(right))
	})
	t.Run("one callback compares both values", func(t *testing.T) {
		left := Codec{Name: "x-framed", FMTP: "framing=a"}
		right := left
		right.FMTPMatcher = func(fmtp, other string) bool {
			return strings.TrimPrefix(fmtp, "framing=") == strings.TrimPrefix(other, "framing=")
		}

		left.FMTP = "a"
		require.True(t, left.Matches(right))
		require.True(t, right.Matches(left))
		right.FMTP = "framing=b"
		require.False(t, left.Matches(right))
		require.False(t, right.Matches(left))

		left.FMTPMatcher = matchAnyFMTP
		require.True(t, left.Matches(right))
		require.False(t, right.Matches(left))
	})
}

func requireCodecsEqual(t *testing.T, want, got []Codec) {
	t.Helper()
	require.Len(t, got, len(want))
	for i, expected := range want {
		actual := got[i]
		require.Equal(t, expected.FMTPMatcher == nil, actual.FMTPMatcher == nil)
		expected.FMTPMatcher = nil
		actual.FMTPMatcher = nil
		require.Equal(t, expected, actual)
	}
}

func TestCodecsFromSDPReadFormatParameters(t *testing.T) {
	formats := []string{"99", "9", "18", "0", "8", "101", "110"}
	attrs := []string{
		"fmtp:199 wrong-payload=1",
		"fmtp:99  octet-align=1; mode-set=0,1,2  ", // Before rtpmap.
		"rtpmap:99 AMR-WB/16000",
		"fmtp:18 annexb=no", // Static payload without rtpmap.
		"fmtp:0 test=pcmu",
		"fmtp:8 test=pcma",
		"rtpmap:101 telephone-event/8000",
		"fmtp:101\t0-15",
		"fmtp:110 orphan=1",      // No mapping for this dynamic payload.
		"rtpmap:99 AMR-WB/16000", // Duplicate mapping must not duplicate codec.
	}
	codecs := make([]Codec, len(formats))
	n, err := CodecsFromSDPRead(formats, attrs, codecs)
	require.NoError(t, err)
	require.Equal(t, 6, n)
	want := []Codec{
		{Name: "AMR-WB", PayloadType: 99, SampleRate: 16000, SampleDur: 20 * time.Millisecond, NumChannels: 1, FMTP: "octet-align=1; mode-set=0,1,2"},
		CodecAudioG722, CodecAudioG729, CodecAudioUlaw, CodecAudioAlaw, CodecTelephoneEvent8000,
	}
	want[2].FMTP = "annexb=no"
	want[3].FMTP = "test=pcmu"
	want[4].FMTP = "test=pcma"
	want[5].FMTP = "0-15"
	want[5].FMTPMatcher = nil
	requireCodecsEqual(t, want, codecs[:n])
}

func TestCodecsFromSDPReadErrors(t *testing.T) {
	formats := []string{"invalid", "100", "101", "102", "18"}
	codecs := make([]Codec, len(formats))
	n, err := CodecsFromSDPRead(formats, []string{
		"rtpmap:100 ", "rtpmap:101 broken", "rtpmap:102 opus/bad/2",
	}, codecs)
	require.Error(t, err)
	requireCodecsEqual(t, []Codec{CodecAudioG729}, codecs[:n])
}

func TestCodecStaticPayloadTypes(t *testing.T) {
	for _, want := range []Codec{CodecAudioG722, CodecAudioG729} {
		codec, err := CodecAudioFromPayloadType(want.PayloadType)
		require.NoError(t, err)
		requireCodecsEqual(t, []Codec{want, want}, []Codec{codec, CodecFromPayloadType(want.PayloadType)})
	}
}
