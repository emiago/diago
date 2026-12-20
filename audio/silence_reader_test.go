package audio

import (
	"bytes"
	"io"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestSilenceReader(t *testing.T) {
	var reader SilenceReader
	for _, size := range []int{0, 1, 320, 3840} {
		buf := bytes.Repeat([]byte{0xff}, size)
		n, err := reader.Read(buf)
		require.NoError(t, err)
		require.Equal(t, size, n)
		require.Equal(t, make([]byte, size), buf)
	}

	reader.Stop()
	for _, buf := range [][]byte{nil, {1, 2, 3}} {
		before := bytes.Clone(buf)
		n, err := reader.Read(buf)
		require.ErrorIs(t, err, io.EOF)
		require.Zero(t, n)
		require.Equal(t, before, buf)
	}

	reader.Start()
	buf := bytes.Repeat([]byte{0xff}, 320)
	n, err := reader.Read(buf)
	require.NoError(t, err)
	require.Equal(t, len(buf), n)
	require.Equal(t, make([]byte, len(buf)), buf)
}
