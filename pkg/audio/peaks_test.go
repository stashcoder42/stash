package audio

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"testing/iotest"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func pcm(samples ...int16) []byte {
	var buf bytes.Buffer
	for _, s := range samples {
		_ = binary.Write(&buf, binary.LittleEndian, s)
	}
	return buf.Bytes()
}

func TestReducePeaksFewerSamplesThanBuckets(t *testing.T) {
	peaks, n, err := ReducePeaks(bytes.NewReader(pcm(0, 16384, -32768)), 10)
	require.NoError(t, err)
	assert.Equal(t, int64(3), n)
	assert.Equal(t, []float64{0, 0.5, 1}, peaks)
}

func TestReducePeaksExactBucketCount(t *testing.T) {
	// 8 samples into 4 buckets: each bucket takes the max abs of a pair
	data := pcm(1000, -2000, 0, 0, 32767, 0, -16384, 8192)
	peaks, n, err := ReducePeaks(bytes.NewReader(data), 4)
	require.NoError(t, err)
	assert.Equal(t, int64(8), n)
	assert.Equal(t, []float64{0.061, 0, 1, 0.5}, peaks)
}

func TestReducePeaksLongStreamIsBoundedAndPlacesPeaks(t *testing.T) {
	const buckets = 100
	const total = 1_000_003 // not a multiple of anything convenient

	samples := make([]int16, total)
	// a single loud spike 3/4 of the way in, everything else quiet
	spike := total * 3 / 4
	samples[spike] = -32768
	for i := range samples {
		if i != spike {
			samples[i] = 100
		}
	}

	peaks, n, err := ReducePeaks(bytes.NewReader(pcm(samples...)), buckets)
	require.NoError(t, err)
	assert.Equal(t, int64(total), n)
	require.Len(t, peaks, buckets)

	loud := -1
	for i, v := range peaks {
		if v == 1 {
			assert.Equal(t, -1, loud, "only one bucket should hold the spike")
			loud = i
		} else {
			assert.Equal(t, 0.0031, v)
		}
	}
	assert.InDelta(t, 75, loud, 1, "spike should land 3/4 of the way through")
}

func TestReducePeaksHandlesOddReads(t *testing.T) {
	// one byte per Read splits every sample across reads
	data := pcm(16384, -16384, 32767, 0)
	peaks, n, err := ReducePeaks(iotest.OneByteReader(bytes.NewReader(data)), 2)
	require.NoError(t, err)
	assert.Equal(t, int64(4), n)
	assert.Equal(t, []float64{0.5, 1}, peaks)
}

func TestReducePeaksIgnoresTrailingOddByte(t *testing.T) {
	data := append(pcm(16384), 0x7f)
	peaks, n, err := ReducePeaks(bytes.NewReader(data), 2)
	require.NoError(t, err)
	assert.Equal(t, int64(1), n)
	assert.Equal(t, []float64{0.5}, peaks)
}

func TestReducePeaksEmpty(t *testing.T) {
	peaks, n, err := ReducePeaks(bytes.NewReader(nil), 2)
	require.NoError(t, err)
	assert.Equal(t, int64(0), n)
	assert.Empty(t, peaks)
}

func TestReducePeaksReadError(t *testing.T) {
	_, _, err := ReducePeaks(iotest.ErrReader(io.ErrClosedPipe), 2)
	assert.ErrorIs(t, err, io.ErrClosedPipe)
}

// The reducer must stream: memory must not grow with input length.
func TestReducePeaksConstantMemory(t *testing.T) {
	r := newPeakReducer(PeakBuckets)
	for i := 0; i < 10_000_000; i++ {
		r.add(int16(i))
	}
	assert.LessOrEqual(t, cap(r.bins), 2*PeakBuckets)
	assert.Len(t, r.result(), PeakBuckets)
}

func TestWritePeaks(t *testing.T) {
	path := filepath.Join(t.TempDir(), "audio_peaks", "abc.json")
	want := &Peaks{Duration: 1.5, Peaks: []float64{0, 0.5, 1}}

	require.NoError(t, WritePeaks(path, want))

	info, err := os.Stat(path)
	require.NoError(t, err)
	if runtime.GOOS != "windows" {
		assert.Equal(t, os.FileMode(0644), info.Mode().Perm())
	}

	data, err := os.ReadFile(path)
	require.NoError(t, err)
	var got Peaks
	require.NoError(t, json.Unmarshal(data, &got))
	assert.Equal(t, *want, got)

	// no temporary files left behind
	entries, err := os.ReadDir(filepath.Dir(path))
	require.NoError(t, err)
	assert.Len(t, entries, 1)
}
