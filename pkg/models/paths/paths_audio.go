package paths

import (
	"path/filepath"
)

type audioPaths struct {
	generatedPaths
}

func newAudioPaths(p Paths) *audioPaths {
	return &audioPaths{
		generatedPaths: *p.Generated,
	}
}

// GetPeaksPath returns the path of the generated waveform peaks file for the
// audio file with the given checksum.
func (ap *audioPaths) GetPeaksPath(checksum string) string {
	return filepath.Join(ap.AudioPeaks, checksum+".json")
}
