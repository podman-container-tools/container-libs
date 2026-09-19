package archive

import (
	"os"
	"sync"
	"time"

	"go.podman.io/image/v5/internal/tmpdir"
	"go.podman.io/image/v5/types"
)

// Writer manages an in-progress OCI archive and allows adding images to it.
type Writer struct {
	// tempDir holds the staged OCI layout that will be tarred on Close.
	tempDir string
	// user-specified destination path
	path string

	// The following state can only be accessed with the mutex held.
	mutex     sync.Mutex
	hadCommit bool
	timestamp *time.Time
	closed    bool
}

// NewWriter returns a new Writer for creating an archive at path.
// The caller should call .Close() on the returned object.
func NewWriter(sys *types.SystemContext, path string) (*Writer, error) {
	tempDir, err := tmpdir.MkDirBigFileTemp(sys, "oci")
	if err != nil {
		return nil, err
	}
	return &Writer{
		tempDir: tempDir,
		path:    path,
	}, nil
}

// NewReference returns an image reference to add an image to the archive.
// Multiple images can be added using this method. Note that name must be
// unique (or empty for an unnamed image).
func (w *Writer) NewReference(name string) (types.ImageReference, error) {
	return newReference(w.path, name, -1, nil, w)
}

// imageCommitted notifies the Writer that at least one image was successfully
// committed to the staged OCI layout.
func (w *Writer) imageCommitted(timestamp *time.Time) {
	w.mutex.Lock()
	defer w.mutex.Unlock()
	w.hadCommit = true
	if timestamp != nil {
		ts := *timestamp
		w.timestamp = &ts
	}
}

// Close writes the archive if at least one image was committed and deletes the
// temporary staging directory. No more images can be added after Close is called.
func (w *Writer) Close() error {
	w.mutex.Lock()
	if w.closed {
		w.mutex.Unlock()
		return nil
	}
	w.closed = true
	hadCommit := w.hadCommit
	timestamp := w.timestamp
	w.mutex.Unlock()

	defer os.RemoveAll(w.tempDir)
	if !hadCommit {
		return nil
	}
	return tarDirectory(w.tempDir, w.path, timestamp)
}
