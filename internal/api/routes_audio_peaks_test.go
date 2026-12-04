//go:build integration
// +build integration

package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os/exec"
	"path/filepath"
	"strconv"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"github.com/stashapp/stash/internal/manager"
	"github.com/stashapp/stash/pkg/audio"
	"github.com/stashapp/stash/pkg/ffmpeg"
	"github.com/stashapp/stash/pkg/fsutil"
	"github.com/stashapp/stash/pkg/models"
	"github.com/stashapp/stash/pkg/models/mocks"
	"github.com/stashapp/stash/pkg/models/paths"
)

// Generating peaks writes a file keyed by the audio's checksum, and the
// /audio/{id}/peaks route serves it; before generation the route 404s.
func TestAudioPeaksGenerateAndServe(t *testing.T) {
	ffmpegPath, err := exec.LookPath("ffmpeg")
	if err != nil {
		t.Skip("ffmpeg not found")
	}

	const duration = 5.0

	formats := []struct {
		name string
		file string
		args []string
	}{
		{"mp3 cbr", "cbr.mp3", []string{"-c:a", "libmp3lame", "-b:a", "192k"}},
		{"mp3 vbr", "vbr.mp3", []string{"-c:a", "libmp3lame", "-q:a", "3"}},
		{"m4a", "aac.m4a", []string{"-c:a", "aac", "-b:a", "128k"}},
		{"wav", "pcm.wav", []string{"-c:a", "pcm_s16le"}},
		{"flac", "lossless.flac", []string{"-c:a", "flac"}},
	}

	dir := t.TempDir()
	p := paths.NewPaths(filepath.Join(dir, "generated"), filepath.Join(dir, "blobs"))
	encoder := ffmpeg.NewEncoder(ffmpegPath)

	for i, tt := range formats {
		t.Run(tt.name, func(t *testing.T) {
			src := filepath.Join(dir, tt.file)
			args := append([]string{"-v", "error", "-f", "lavfi", "-i", "sine=frequency=440:duration=5"}, tt.args...)
			args = append(args, "-y", src)
			out, err := exec.Command(ffmpegPath, args...).CombinedOutput()
			require.NoError(t, err, string(out))

			a := &models.Audio{ID: i + 1, Path: src, Checksum: "checksum" + tt.file}

			db := mocks.NewDatabase()
			db.Audio.On("Find", mock.Anything, a.ID).Return(a, nil)
			repo := db.Repository()
			router := audioRoutes{
				routes:      routes{txnManager: repo.TxnManager},
				audioFinder: repo.Audio,
				fileGetter:  repo.File,
				paths:       &p,
			}.Routes()

			get := func() *httptest.ResponseRecorder {
				w := httptest.NewRecorder()
				router.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/"+strconv.Itoa(a.ID)+"/peaks", nil))
				return w
			}

			assert.Equal(t, http.StatusNotFound, get().Code, "peaks served before generation")

			task := &manager.GenerateAudioPeaksTask{
				Audio:       *a,
				FFMpeg:      encoder,
				LockManager: fsutil.NewReadLockManager(),
				Paths:       &p,
			}
			task.Start(context.Background())

			exists, _ := fsutil.FileExists(p.Audio.GetPeaksPath(a.Checksum))
			require.True(t, exists, "peaks file not written")

			w := get()
			require.Equal(t, http.StatusOK, w.Code)
			assert.Equal(t, "application/json", w.Header().Get("Content-Type"))

			var got audio.Peaks
			require.NoError(t, json.Unmarshal(w.Body.Bytes(), &got))

			// encoder padding can add a few ms
			assert.InDelta(t, duration, got.Duration, 0.1)
			require.Len(t, got.Peaks, audio.PeakBuckets)

			// a steady tone: no silent gap at the end, and level throughout
			trailingZeros := 0
			for j := len(got.Peaks) - 1; j >= 0 && got.Peaks[j] == 0; j-- {
				trailingZeros++
			}
			assert.LessOrEqual(t, trailingZeros, 5)
			mid := got.Peaks[audio.PeakBuckets/2]
			assert.Greater(t, mid, 0.05)
			assert.LessOrEqual(t, mid, 1.0)
		})
	}
}
