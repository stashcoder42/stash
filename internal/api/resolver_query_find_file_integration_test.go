//go:build integration
// +build integration

package api

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"

	gqlHandler "github.com/99designs/gqlgen/graphql/handler"
	gqlTransport "github.com/99designs/gqlgen/graphql/handler/transport"

	"github.com/stashapp/stash/internal/api/loaders"
	"github.com/stashapp/stash/internal/manager/config"
	"github.com/stashapp/stash/pkg/models"
	"github.com/stashapp/stash/pkg/sqlite"

	// necessary to register custom migrations
	_ "github.com/stashapp/stash/pkg/sqlite/migrations"
)

// openTestDatabase opens a fresh migrated sqlite database in a temp dir.
func openTestDatabase(t *testing.T) *sqlite.Database {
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

// graphqlPost runs a query against a GraphQL server backed by repo and
// returns the decoded response.
func graphqlPost(t *testing.T, repo models.Repository, query string) map[string]interface{} {
	t.Helper()

	srv := gqlHandler.New(NewExecutableSchema(Config{Resolvers: &Resolver{repository: repo}}))
	srv.AddTransport(gqlTransport.POST{})
	handler := loaders.Middleware{Repository: repo}.Middleware(srv)

	body, err := json.Marshal(map[string]string{"query": query})
	if err != nil {
		t.Fatal(err)
	}

	req := httptest.NewRequest(http.MethodPost, "/graphql", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	var resp map[string]interface{}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decoding response %q: %v", rec.Body.String(), err)
	}

	return resp
}

func TestFindFilesReturnsAudioFile(t *testing.T) {
	db := openTestDatabase(t)
	repo := db.Repository()
	ctx := context.Background()

	dir := filepath.Join(string(filepath.Separator), "library", "audio")
	now := time.Now().Truncate(time.Second)

	if err := repo.WithTxn(ctx, func(ctx context.Context) error {
		folder := &models.Folder{Path: dir, CreatedAt: now, UpdatedAt: now}
		if err := repo.Folder.Create(ctx, folder); err != nil {
			return err
		}

		f := &models.AudioFile{
			BaseFile: &models.BaseFile{
				Path:           filepath.Join(dir, "clip.mp3"),
				Basename:       "clip.mp3",
				ParentFolderID: folder.ID,
				Size:           1234,
				CreatedAt:      now,
				UpdatedAt:      now,
			},
			Format:     "mp3",
			Duration:   42.5,
			AudioCodec: "mp3",
			SampleRate: 44100,
			BitRate:    192000,
		}
		return repo.File.Create(ctx, f)
	}); err != nil {
		t.Fatalf("populating database: %v", err)
	}

	resp := graphqlPost(t, repo, `{
		findFiles(file_filter: {path: {value: "/library/audio", modifier: INCLUDES}}) {
			count
			files { __typename path ... on AudioFile { duration audio_codec } }
		}
	}`)

	if errs, ok := resp["errors"]; ok {
		t.Fatalf("findFiles returned errors: %v", errs)
	}

	result := resp["data"].(map[string]interface{})["findFiles"].(map[string]interface{})
	if got := result["count"]; got != float64(1) {
		t.Errorf("count = %v, want 1", got)
	}

	files := result["files"].([]interface{})
	if len(files) != 1 {
		t.Fatalf("got %d files, want 1", len(files))
	}

	file := files[0].(map[string]interface{})
	if got := file["__typename"]; got != "AudioFile" {
		t.Errorf("__typename = %v, want AudioFile", got)
	}
	if got := file["duration"]; got != 42.5 {
		t.Errorf("duration = %v, want 42.5", got)
	}
	if got := file["audio_codec"]; got != "mp3" {
		t.Errorf("audio_codec = %v, want mp3", got)
	}
}

func TestFindFilesDurationIncludesAudio(t *testing.T) {
	db := openTestDatabase(t)
	repo := db.Repository()
	ctx := context.Background()

	dir := filepath.Join(string(filepath.Separator), "library", "audio")
	now := time.Now().Truncate(time.Second)

	var ids []models.FileID
	if err := repo.WithTxn(ctx, func(ctx context.Context) error {
		folder := &models.Folder{Path: dir, CreatedAt: now, UpdatedAt: now}
		if err := repo.Folder.Create(ctx, folder); err != nil {
			return err
		}

		for _, a := range []struct {
			name     string
			duration float64
		}{{"a.mp3", 10.5}, {"b.mp3", 20.25}} {
			f := &models.AudioFile{
				BaseFile: &models.BaseFile{
					Path:           filepath.Join(dir, a.name),
					Basename:       a.name,
					ParentFolderID: folder.ID,
					CreatedAt:      now,
					UpdatedAt:      now,
				},
				Format:     "mp3",
				Duration:   a.duration,
				AudioCodec: "mp3",
			}
			if err := repo.File.Create(ctx, f); err != nil {
				return err
			}
			ids = append(ids, f.ID)
		}
		return nil
	}); err != nil {
		t.Fatalf("populating database: %v", err)
	}

	queries := map[string]string{
		"filter": `{ findFiles(file_filter: {path: {value: "/library/audio", modifier: INCLUDES}}) { count duration } }`,
		"ids":    fmt.Sprintf(`{ findFiles(ids: ["%d", "%d"]) { count duration } }`, ids[0], ids[1]),
	}

	for name, query := range queries {
		t.Run(name, func(t *testing.T) {
			resp := graphqlPost(t, repo, query)
			if errs, ok := resp["errors"]; ok {
				t.Fatalf("findFiles returned errors: %v", errs)
			}

			result := resp["data"].(map[string]interface{})["findFiles"].(map[string]interface{})
			if got := result["count"]; got != float64(2) {
				t.Errorf("count = %v, want 2", got)
			}
			if got := result["duration"]; got != 30.75 {
				t.Errorf("duration = %v, want 30.75", got)
			}
		})
	}
}
