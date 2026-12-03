package manager

import (
	"context"
	"fmt"
	"time"

	"github.com/stashapp/stash/pkg/audio"
	"github.com/stashapp/stash/pkg/ffmpeg"
	"github.com/stashapp/stash/pkg/fsutil"
	"github.com/stashapp/stash/pkg/logger"
	"github.com/stashapp/stash/pkg/models"
	"github.com/stashapp/stash/pkg/models/paths"
)

// GenerateAudioPeaksTask generates the waveform peaks file of an audio's
// primary file. The file is keyed by the primary file's MD5 checksum, so a
// changed file gets new peaks and audios sharing a file share them.
type GenerateAudioPeaksTask struct {
	Audio     models.Audio
	Overwrite bool

	FFMpeg      *ffmpeg.FFMpeg
	LockManager *fsutil.ReadLockManager
	Paths       *paths.Paths
}

func newGenerateAudioPeaksTask(a models.Audio, overwrite bool) *GenerateAudioPeaksTask {
	return &GenerateAudioPeaksTask{
		Audio:       a,
		Overwrite:   overwrite,
		FFMpeg:      instance.FFMpeg,
		LockManager: instance.ReadLockManager,
		Paths:       instance.Paths,
	}
}

func (t *GenerateAudioPeaksTask) GetDescription() string {
	return fmt.Sprintf("Generating peaks for %s", t.Audio.Path)
}

func (t *GenerateAudioPeaksTask) Start(ctx context.Context) {
	if !t.required() {
		return
	}

	outputPath := t.Paths.Audio.GetPeaksPath(t.Audio.Checksum)
	start := time.Now()

	peaks, err := audio.GeneratePeaks(ctx, t.FFMpeg, t.LockManager, t.Audio.Path)
	if err != nil {
		if ctx.Err() == nil {
			logger.Errorf("error generating peaks for %s: %v", t.Audio.Path, err)
		}
		return
	}

	if err := audio.WritePeaks(outputPath, peaks); err != nil {
		logger.Errorf("error writing peaks for %s: %v", t.Audio.Path, err)
		return
	}

	logger.Debugf("Generated %d peaks for %s in %s", len(peaks.Peaks), t.Audio.Path, time.Since(start))
}

func (t *GenerateAudioPeaksTask) required() bool {
	if t.Audio.Path == "" || t.Audio.Checksum == "" {
		return false
	}

	if t.Overwrite {
		return true
	}

	exists, _ := fsutil.FileExists(t.Paths.Audio.GetPeaksPath(t.Audio.Checksum))
	return !exists
}
