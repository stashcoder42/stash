package manager

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/stashapp/stash/internal/manager/config"
	"github.com/stashapp/stash/pkg/file"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// setupAudioExcludeTest points the manager and config singletons at a config
// with two libraries: one that includes audio and one that excludes it.
// It returns an audio file path in each.
func setupAudioExcludeTest(t *testing.T) (included, excluded string) {
	t.Helper()

	root := t.TempDir()
	includedLib := filepath.Join(root, "included")
	excludedLib := filepath.Join(root, "excluded")

	included = filepath.Join(includedLib, "talk.m4a")
	excluded = filepath.Join(excludedLib, "talk.m4a")
	for _, p := range []string{included, excluded} {
		require.NoError(t, os.MkdirAll(filepath.Dir(p), 0755))
		require.NoError(t, os.WriteFile(p, []byte("test"), 0644))
	}

	cfg := config.InitializeEmpty()
	cfg.SetInterface(config.Stash, []*config.StashConfig{
		{Path: includedLib},
		{Path: excludedLib, ExcludeAudio: true},
	})
	cfg.SetString(config.Generated, filepath.Join(root, "generated"))

	oldInstance := instance
	instance = &Manager{Config: cfg}
	t.Cleanup(func() { instance = oldInstance })

	return included, excluded
}

func TestUseAsAudioHonorsExcludeAudio(t *testing.T) {
	included, excluded := setupAudioExcludeTest(t)

	assert.True(t, useAsAudio(included), "audio in a library that includes audio")
	assert.False(t, useAsAudio(excluded), "audio in a library with excludeAudio")
}

func TestVerifyFilterAudio(t *testing.T) {
	included, excluded := setupAudioExcludeTest(t)

	f := newVerifyFilter(instance.Config)
	f.stashIgnoreFilter = file.NewStashIgnoreFilter()

	accept := func(p string) bool {
		info, err := os.Stat(p)
		require.NoError(t, err)
		return f.Accept(context.Background(), p, info, "")
	}

	assert.True(t, accept(included), "audio in a library that includes audio must not be marked missing")
	assert.False(t, accept(excluded), "audio in a library with excludeAudio must be marked missing")
}
