package audio

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"

	"github.com/stashapp/stash/pkg/ffmpeg"
	"github.com/stashapp/stash/pkg/fsutil"
)

const (
	// PeakBuckets is the number of amplitude buckets stored per audio file,
	// regardless of duration, so the payload stays constant. It exceeds the
	// pixel width of any realistic player.
	PeakBuckets = 2000

	// PeakSampleRate is the mono sample rate ffmpeg resamples to before the
	// samples reach Go, so Go never sees the full-rate signal.
	PeakSampleRate = 8000

	peakMaxAmplitude = 32768
)

// Peaks is the content of a generated peaks file.
type Peaks struct {
	// Duration in seconds of the decoded audio, measured from the sample
	// count rather than the container, so it is accurate for VBR files.
	Duration float64 `json:"duration"`
	// Peaks holds up to PeakBuckets amplitude values in 0..1, each the
	// maximum absolute sample of an equal-width slice of the audio.
	Peaks []float64 `json:"peaks"`
}

// peakReducer reduces a stream of samples of unknown length to a bounded
// number of bins using constant memory. It keeps at most 2*buckets bins; when
// full it merges adjacent pairs and doubles the bin width.
type peakReducer struct {
	buckets int
	bins    []int32
	width   int64
	inBin   int64
	cur     int32
	samples int64
}

func newPeakReducer(buckets int) *peakReducer {
	return &peakReducer{
		buckets: buckets,
		bins:    make([]int32, 0, 2*buckets),
		width:   1,
	}
}

func (p *peakReducer) add(sample int16) {
	v := int32(sample)
	if v < 0 {
		v = -v
	}
	if v > p.cur {
		p.cur = v
	}

	p.samples++
	p.inBin++
	if p.inBin == p.width {
		p.push()
	}
}

func (p *peakReducer) push() {
	p.bins = append(p.bins, p.cur)
	p.cur = 0
	p.inBin = 0

	if len(p.bins) == 2*p.buckets {
		for i := 0; i < p.buckets; i++ {
			p.bins[i] = max(p.bins[2*i], p.bins[2*i+1])
		}
		p.bins = p.bins[:p.buckets]
		p.width *= 2
	}
}

// result returns at most buckets values. Every bin but the last covers the
// same number of samples, so buckets map evenly onto time.
func (p *peakReducer) result() []float64 {
	bins := p.bins
	if p.inBin > 0 {
		bins = append(bins, p.cur)
	}

	n := len(bins)
	if n <= p.buckets {
		ret := make([]float64, n)
		for i, v := range bins {
			ret[i] = normalisePeak(v)
		}
		return ret
	}

	ret := make([]float64, p.buckets)
	for i := range ret {
		start := i * n / p.buckets
		end := (i + 1) * n / p.buckets
		var m int32
		for _, v := range bins[start:end] {
			m = max(m, v)
		}
		ret[i] = normalisePeak(m)
	}
	return ret
}

// normalisePeak scales to 0..1 and rounds to 4 decimals, below one pixel of
// vertical resolution, which keeps the JSON small.
func normalisePeak(v int32) float64 {
	return math.Round(float64(v)/peakMaxAmplitude*10000) / 10000
}

// ReducePeaks reads mono signed 16-bit little-endian PCM from r and reduces it
// to at most buckets peak values. It consumes r as a stream with constant
// memory: the PCM is never held in full. It returns the peaks and the number
// of samples read. A trailing odd byte is ignored.
func ReducePeaks(r io.Reader, buckets int) ([]float64, int64, error) {
	if buckets < 1 {
		return nil, 0, errors.New("buckets must be positive")
	}

	reducer := newPeakReducer(buckets)
	buf := make([]byte, 64*1024)
	var carry []byte

	for {
		n, err := r.Read(buf)
		if n > 0 {
			data := buf[:n]
			if len(carry) > 0 {
				data = append(carry, data...)
				carry = nil
			}

			even := len(data) &^ 1
			for i := 0; i < even; i += 2 {
				reducer.add(int16(uint16(data[i]) | uint16(data[i+1])<<8))
			}
			if even < len(data) {
				carry = []byte{data[even]}
			}
		}

		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, reducer.samples, err
		}
	}

	return reducer.result(), reducer.samples, nil
}

// GeneratePeaks decodes the audio at inputPath with ffmpeg, resampled to
// PeakSampleRate mono, and reduces it to PeakBuckets peaks while reading
// ffmpeg's stdout. lockManager may be nil.
func GeneratePeaks(ctx context.Context, encoder *ffmpeg.FFMpeg, lockManager *fsutil.ReadLockManager, inputPath string) (*Peaks, error) {
	args := []string{
		"-hide_banner",
		"-v", "error",
		"-nostdin",
		"-i", inputPath,
		"-map", "0:a:0",
		"-vn",
		"-ac", "1",
		"-af", fmt.Sprintf("aresample=%d", PeakSampleRate),
		"-c:a", "pcm_s16le",
		"-f", "s16le",
		"-",
	}

	var lockCtx *fsutil.LockContext
	if lockManager != nil {
		lockCtx = lockManager.ReadLock(ctx, inputPath)
		defer lockCtx.Cancel()
		ctx = lockCtx
	}

	cmd := encoder.Command(ctx, args)
	if lockCtx != nil {
		lockCtx.AttachCommand(cmd)
	}

	var stderr bytes.Buffer
	cmd.Stderr = &stderr

	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, fmt.Errorf("creating ffmpeg stdout pipe: %w", err)
	}

	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("starting ffmpeg: %w", err)
	}

	peaks, samples, readErr := ReducePeaks(bufio.NewReaderSize(stdout, 64*1024), PeakBuckets)
	if readErr != nil {
		// drain so ffmpeg is not blocked writing to a full pipe
		_, _ = io.Copy(io.Discard, stdout)
	}

	waitErr := cmd.Wait()
	if readErr != nil {
		return nil, fmt.Errorf("reading pcm stream: %w", readErr)
	}
	if waitErr != nil {
		return nil, fmt.Errorf("ffmpeg peaks generation failed: %w: %s", waitErr, stderr.String())
	}

	if samples == 0 {
		return nil, errors.New("no audio samples decoded")
	}

	return &Peaks{
		Duration: float64(samples) / PeakSampleRate,
		Peaks:    peaks,
	}, nil
}

// WritePeaks writes peaks as JSON to path, via a temporary file in the same
// directory so readers never see a partial file.
func WritePeaks(path string, peaks *Peaks) error {
	data, err := json.Marshal(peaks)
	if err != nil {
		return fmt.Errorf("encoding peaks: %w", err)
	}

	dir := filepath.Dir(path)
	if err := fsutil.EnsureDirAll(dir); err != nil {
		return fmt.Errorf("creating peaks directory: %w", err)
	}

	tmp, err := os.CreateTemp(dir, filepath.Base(path)+".*.tmp")
	if err != nil {
		return fmt.Errorf("creating temporary peaks file: %w", err)
	}
	tmpName := tmp.Name()

	// CreateTemp makes the file 0600; match other generated files
	if err := tmp.Chmod(0644); err != nil {
		tmp.Close()
		os.Remove(tmpName)
		return fmt.Errorf("setting peaks file mode: %w", err)
	}

	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		os.Remove(tmpName)
		return fmt.Errorf("writing peaks: %w", err)
	}
	if err := tmp.Close(); err != nil {
		os.Remove(tmpName)
		return fmt.Errorf("writing peaks: %w", err)
	}

	if err := os.Rename(tmpName, path); err != nil {
		os.Remove(tmpName)
		return fmt.Errorf("renaming peaks file: %w", err)
	}

	return nil
}
