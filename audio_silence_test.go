package diago

import (
	"bytes"
	"io"
	"testing"
	"time"

	"github.com/emiago/diago/audio"
	"github.com/emiago/diago/media"
	"github.com/stretchr/testify/require"
)

func TestAudioSilenceReaderPlay(t *testing.T) {
	for _, tc := range []struct {
		codec   media.Codec
		silence byte
	}{
		{media.CodecAudioUlaw, 0xff},
		{media.CodecAudioAlaw, 0xd5},
	} {
		t.Run(tc.codec.Name, func(t *testing.T) {
			var silence audio.SilenceReader
			output, writer := io.Pipe()
			defer output.Close()
			defer writer.Close()
			playback := NewAudioPlayback(writer, tc.codec)
			type result struct {
				written int64
				err     error
			}
			done := make(chan result, 1)
			go func() {
				n, err := playback.Play(&silence, "audio/pcm")
				writer.Close()
				done <- result{n, err}
			}()
			// Close the pipe if playback stalls, keeping the test bounded.
			timer := time.AfterFunc(5*time.Second, func() { output.CloseWithError(io.ErrNoProgress) })
			defer timer.Stop()

			frame := make([]byte, tc.codec.Samples16())
			for range 3 {
				_, err := io.ReadFull(output, frame)
				require.NoError(t, err)
				require.Equal(t, bytes.Repeat([]byte{tc.silence}, len(frame)), frame)
			}
			silence.Stop()
			// Allow any write already in progress to finish.
			_, err := io.Copy(io.Discard, output)
			require.NoError(t, err)
			select {
			case res := <-done:
				require.NoError(t, res.err)
				require.GreaterOrEqual(t, res.written, int64(3*tc.codec.SamplesPCM(16)))
			case <-time.After(5 * time.Second):
				t.Fatal("playback did not stop")
			}
		})
	}
}
