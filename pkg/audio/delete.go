package audio

import (
	"context"

	"github.com/stashapp/stash/pkg/file"
	"github.com/stashapp/stash/pkg/fsutil"
	"github.com/stashapp/stash/pkg/logger"
	"github.com/stashapp/stash/pkg/models"
	"github.com/stashapp/stash/pkg/models/paths"
)

// FileDeleter is an extension of file.Deleter that handles deletion of audio files.
type FileDeleter struct {
	*file.Deleter

	FileNamingAlgo models.HashAlgorithm
	Paths          *paths.Paths
}

// MarkGeneratedFiles marks for deletion the generated files for the audio
// file with the given checksum: its waveform peaks file. Generated files
// bypass trash and are permanently deleted since they can be regenerated.
func (d *FileDeleter) MarkGeneratedFiles(checksum string) error {
	if checksum == "" || d.Paths == nil || d.Paths.Audio == nil {
		return nil
	}

	peaksPath := d.Paths.Audio.GetPeaksPath(checksum)
	exists, _ := fsutil.FileExists(peaksPath)
	if !exists {
		return nil
	}

	return d.FilesWithoutTrash([]string{peaksPath})
}

// Destroy deletes a audio and its associated relationships from the
// database. The audio's generated peaks file is deleted with it, unless
// another audio's primary file shares the checksum the peaks are keyed by.
func (s *Service) Destroy(ctx context.Context, audio *models.Audio, fileDeleter *FileDeleter, deleteFile, destroyFileEntry bool) error {
	if err := s.markGeneratedFiles(ctx, audio, fileDeleter); err != nil {
		return err
	}

	if deleteFile {
		if err := s.deleteFiles(ctx, audio, fileDeleter); err != nil {
			return err
		}
	} else if destroyFileEntry {
		if err := s.destroyFileEntries(ctx, audio); err != nil {
			return err
		}
	}

	if err := s.Repository.Destroy(ctx, audio.ID); err != nil {
		return err
	}

	return nil
}

// markGeneratedFiles marks the audio's peaks file for deletion when no other
// audio has a file with the same MD5 checksum.
func (s *Service) markGeneratedFiles(ctx context.Context, audio *models.Audio, fileDeleter *FileDeleter) error {
	if fileDeleter == nil || audio.Checksum == "" {
		return nil
	}

	others, err := s.Repository.FindByChecksum(ctx, audio.Checksum)
	if err != nil {
		return err
	}

	for _, o := range others {
		if o.ID != audio.ID {
			// another audio still uses these peaks
			return nil
		}
	}

	return fileDeleter.MarkGeneratedFiles(audio.Checksum)
}

// deleteFiles deletes files from the database and file system
func (s *Service) deleteFiles(ctx context.Context, audio *models.Audio, fileDeleter *FileDeleter) error {
	if err := audio.LoadFiles(ctx, s.Repository); err != nil {
		return err
	}

	for _, f := range audio.Files.List() {
		// only delete files where there is no other associated audio
		otherAudios, err := s.Repository.FindByFileID(ctx, f.ID)
		if err != nil {
			return err
		}

		if len(otherAudios) > 1 {
			// other audios associated, don't remove
			continue
		}

		const deleteFile = true
		logger.Info("Deleting audio file: ", f.Path)
		if err := file.Destroy(ctx, s.File, f, fileDeleter.Deleter, deleteFile); err != nil {
			return err
		}
	}

	return nil
}

// destroyFileEntries destroys file entries from the database without deleting
// the files from the filesystem
func (s *Service) destroyFileEntries(ctx context.Context, audio *models.Audio) error {
	if err := audio.LoadFiles(ctx, s.Repository); err != nil {
		return err
	}

	for _, f := range audio.Files.List() {
		// only destroy file entries where there is no other associated audio
		otherAudios, err := s.Repository.FindByFileID(ctx, f.ID)
		if err != nil {
			return err
		}

		if len(otherAudios) > 1 {
			// other audios associated, don't remove
			continue
		}

		const deleteFile = false
		logger.Info("Destroying audio file entry: ", f.Path)
		if err := file.Destroy(ctx, s.File, f, nil, deleteFile); err != nil {
			return err
		}
	}

	return nil
}
