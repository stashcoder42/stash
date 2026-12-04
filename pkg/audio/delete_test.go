package audio

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/stashapp/stash/pkg/file"
	"github.com/stashapp/stash/pkg/models"
	"github.com/stashapp/stash/pkg/models/mocks"
	"github.com/stashapp/stash/pkg/models/paths"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestDestroyDeletesPeaks(t *testing.T) {
	const (
		audioID  = 1
		otherID  = 2
		checksum = "0123456789abcdef0123456789abcdef"
	)

	tests := []struct {
		name       string
		sharers    []*models.Audio
		wantExists bool
	}{
		{"only this audio", []*models.Audio{{ID: audioID}}, false},
		{"no audio left", nil, false},
		{"shared with another audio", []*models.Audio{{ID: audioID}, {ID: otherID}}, true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p := paths.NewPaths(t.TempDir(), t.TempDir())
			require.NoError(t, os.MkdirAll(p.Generated.AudioPeaks, 0755))
			peaksPath := p.Audio.GetPeaksPath(checksum)
			require.NoError(t, os.WriteFile(peaksPath, []byte("{}"), 0644))

			repo := &mocks.AudioReaderWriter{}
			repo.On("FindByChecksum", context.Background(), checksum).Return(tt.sharers, nil).Once()
			repo.On("Destroy", context.Background(), audioID).Return(nil).Once()

			s := &Service{Repository: repo, Paths: &p}
			fd := &FileDeleter{Deleter: file.NewDeleter(), FileNamingAlgo: models.HashAlgorithmMd5, Paths: &p}

			a := &models.Audio{ID: audioID, Checksum: checksum}
			require.NoError(t, s.Destroy(context.Background(), a, fd, false, false))
			fd.Commit()

			_, err := os.Stat(peaksPath)
			assert.Equal(t, tt.wantExists, err == nil, "peaks file exists")
			repo.AssertExpectations(t)
		})
	}
}

func TestDestroyWithoutPeaks(t *testing.T) {
	p := paths.NewPaths(t.TempDir(), t.TempDir())
	const checksum = "0123456789abcdef0123456789abcdef"

	repo := &mocks.AudioReaderWriter{}
	repo.On("FindByChecksum", context.Background(), checksum).Return(nil, nil).Once()
	repo.On("Destroy", context.Background(), 1).Return(nil).Once()

	s := &Service{Repository: repo, Paths: &p}
	fd := &FileDeleter{Deleter: file.NewDeleter(), Paths: &p}

	require.NoError(t, s.Destroy(context.Background(), &models.Audio{ID: 1, Checksum: checksum}, fd, false, false))
	fd.Commit()

	_, err := os.Stat(filepath.Dir(p.Audio.GetPeaksPath(checksum)))
	assert.True(t, os.IsNotExist(err), "no peaks directory is created")
	repo.AssertExpectations(t)
}
