package task

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stashapp/stash/internal/manager/config"
	"github.com/stashapp/stash/pkg/job"
	"github.com/stashapp/stash/pkg/models"
	"github.com/stashapp/stash/pkg/models/mocks"
	"github.com/stashapp/stash/pkg/models/paths"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
)

// runCleanGenerated runs j through a job manager, so it gets a real
// progress, and waits for it to finish.
func runCleanGenerated(t *testing.T, j *CleanGeneratedJob) {
	t.Helper()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	m := job.NewManager()
	defer m.Stop()
	sub := m.Subscribe(ctx)

	m.Start(ctx, "clean generated", j)

	select {
	case removed := <-sub.RemovedJob:
		require.Equal(t, job.StatusFinished, removed.Status)
	case <-time.After(10 * time.Second):
		t.Fatal("clean generated job did not finish")
	}
}

func TestCleanGeneratedAudioPeaks(t *testing.T) {
	const (
		kept     = "0123456789abcdef0123456789abcdef"
		orphaned = "deadbeefdeadbeefdeadbeefdeadbeef"
	)

	for _, dryRun := range []bool{false, true} {
		name := "delete"
		if dryRun {
			name = "dry run"
		}

		t.Run(name, func(t *testing.T) {
			p := paths.NewPaths(t.TempDir(), t.TempDir())
			require.NoError(t, os.MkdirAll(p.Generated.AudioPeaks, 0755))

			keptPath := p.Audio.GetPeaksPath(kept)
			orphanedPath := p.Audio.GetPeaksPath(orphaned)
			unknownPath := filepath.Join(p.Generated.AudioPeaks, "notes.txt")
			for _, f := range []string{keptPath, orphanedPath, unknownPath} {
				require.NoError(t, os.WriteFile(f, []byte("{}"), 0644))
			}

			db := mocks.NewDatabase()
			db.Audio.On("FindByChecksum", mock.Anything, kept).Return([]*models.Audio{{ID: 1}}, nil).Once()
			db.Audio.On("FindByChecksum", mock.Anything, orphaned).Return(nil, nil).Once()

			runCleanGenerated(t, &CleanGeneratedJob{
				Options:                  CleanGeneratedOptions{AudioPeaks: true, DryRun: dryRun},
				Paths:                    &p,
				BlobsStorageType:         config.BlobStorageTypeFilesystem,
				VideoFileNamingAlgorithm: models.HashAlgorithmMd5,
				Repository:               db.Repository(),
			})

			assert.FileExists(t, keptPath)
			assert.FileExists(t, unknownPath)
			if dryRun {
				assert.FileExists(t, orphanedPath)
			} else {
				assert.NoFileExists(t, orphanedPath)
			}
			db.AssertExpectations(t)
		})
	}
}

func TestCleanGeneratedAudioPeaksMissingDir(t *testing.T) {
	p := paths.NewPaths(filepath.Join(t.TempDir(), "absent"), t.TempDir())
	db := mocks.NewDatabase()

	runCleanGenerated(t, &CleanGeneratedJob{
		Options:                  CleanGeneratedOptions{AudioPeaks: true},
		Paths:                    &p,
		BlobsStorageType:         config.BlobStorageTypeFilesystem,
		VideoFileNamingAlgorithm: models.HashAlgorithmMd5,
		Repository:               db.Repository(),
	})

	db.AssertExpectations(t)
}
