//go:build integration
// +build integration

package manager

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/stashapp/stash/internal/manager/config"
	"github.com/stashapp/stash/pkg/file"
	"github.com/stashapp/stash/pkg/models"
	"github.com/stashapp/stash/pkg/models/jsonschema"
	"github.com/stashapp/stash/pkg/sqlite"

	// Necessary to register custom migrations.
	_ "github.com/stashapp/stash/pkg/sqlite/migrations"
)

func openExportTestDatabase(t *testing.T) *sqlite.Database {
	t.Helper()

	// initialise empty config - needed by some db migrations
	_ = config.InitializeEmpty()

	db := sqlite.NewDatabase()
	if err := db.Open(filepath.Join(t.TempDir(), "stash.sqlite")); err != nil {
		t.Fatalf("opening database: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })

	return db
}

// An audio file exported to JSON and imported into an empty library comes
// back as an AudioFile with its metadata intact.
func TestAudioFileExportImportRoundTrip(t *testing.T) {
	ctx := context.Background()

	src := openExportTestDatabase(t).Repository()

	dir := filepath.Join(string(filepath.Separator), "library", "audio")
	path := filepath.Join(dir, "clip.flac")
	now := time.Now().UTC().Truncate(time.Second)

	want := &models.AudioFile{
		BaseFile: &models.BaseFile{
			DirEntry:  models.DirEntry{ModTime: now},
			Path:      path,
			Basename:  "clip.flac",
			Size:      98765,
			CreatedAt: now,
			UpdatedAt: now,
			Fingerprints: []models.Fingerprint{
				{Type: models.FingerprintTypeMD5, Fingerprint: "d41d8cd98f00b204e9800998ecf8427e"},
			},
		},
		Format:     "flac",
		Duration:   123.25,
		AudioCodec: "flac",
		SampleRate: 48000,
		BitRate:    912000,
	}

	var exported models.File
	if err := src.WithTxn(ctx, func(ctx context.Context) error {
		folder := &models.Folder{Path: dir, CreatedAt: now, UpdatedAt: now}
		if err := src.Folder.Create(ctx, folder); err != nil {
			return err
		}
		want.ParentFolderID = folder.ID
		if err := src.File.Create(ctx, want); err != nil {
			return err
		}

		var err error
		exported, err = src.File.FindByPath(ctx, path, true)
		return err
	}); err != nil {
		t.Fatalf("populating source database: %v", err)
	}

	// export to a json file and read it back, as export/import do
	entry := fileToJSON(exported)
	jsonPath := filepath.Join(t.TempDir(), entry.Filename())
	if err := jsonschema.SaveFileFile(jsonPath, entry); err != nil {
		t.Fatalf("saving file json: %v", err)
	}
	loaded, err := jsonschema.LoadFileFile(jsonPath)
	if err != nil {
		t.Fatalf("loading file json: %v", err)
	}

	dst := openExportTestDatabase(t).Repository()

	var imported models.File
	if err := dst.WithTxn(ctx, func(ctx context.Context) error {
		importer := &file.Importer{
			ReaderWriter: dst.File,
			FolderStore:  dst.Folder,
			Input:        loaded,
		}
		if err := performImport(ctx, importer, ImportDuplicateEnumFail); err != nil {
			return err
		}

		var err error
		imported, err = dst.File.FindByPath(ctx, path, true)
		return err
	}); err != nil {
		t.Fatalf("importing: %v", err)
	}

	got, ok := imported.(*models.AudioFile)
	if !ok {
		t.Fatalf("imported file is %T, want *models.AudioFile", imported)
	}

	if got.Format != want.Format || got.Duration != want.Duration ||
		got.AudioCodec != want.AudioCodec || got.SampleRate != want.SampleRate ||
		got.BitRate != want.BitRate {
		t.Errorf("imported metadata = %+v, want format=%s duration=%v codec=%s sample_rate=%d bitrate=%d",
			*got, want.Format, want.Duration, want.AudioCodec, want.SampleRate, want.BitRate)
	}
	if got.Size != want.Size {
		t.Errorf("size = %d, want %d", got.Size, want.Size)
	}
	if !got.ModTime.Equal(now) {
		t.Errorf("mod_time = %v, want %v", got.ModTime, now)
	}
	if v := got.Fingerprints.Get(models.FingerprintTypeMD5); v != "d41d8cd98f00b204e9800998ecf8427e" {
		t.Errorf("md5 fingerprint = %v, want d41d8cd98f00b204e9800998ecf8427e", v)
	}
}
