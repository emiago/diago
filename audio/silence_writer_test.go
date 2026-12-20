package audio

import (
	"bytes"
	"io"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestSilenceWriter(t *testing.T) {
	var writer SilenceWriter
	for _, size := range []int{0, 1, 320, 3840} {
		buf := bytes.Repeat([]byte{0xff}, size)
		n, err := io.Copy(&writer, bytes.NewReader(buf))
		require.NoError(t, err)
		require.Equal(t, int64(size), n)
		require.Equal(t, bytes.Repeat([]byte{0xff}, size), buf)
	}

	writer.Stop()
	for _, buf := range [][]byte{nil, {1, 2, 3}} {
		before := bytes.Clone(buf)
		n, err := writer.Write(buf)
		require.ErrorIs(t, err, io.EOF)
		require.Zero(t, n)
		require.Equal(t, before, buf)
	}

	writer.Start()
	buf := bytes.Repeat([]byte{0xff}, 320)
	n, err := writer.Write(buf)
	require.NoError(t, err)
	require.Equal(t, len(buf), n)
	require.Equal(t, bytes.Repeat([]byte{0xff}, len(buf)), buf)
}
