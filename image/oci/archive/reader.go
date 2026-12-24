package archive

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"

	imgspecv1 "github.com/opencontainers/image-spec/specs-go/v1"
	"go.podman.io/image/v5/internal/private"
	"go.podman.io/image/v5/internal/tmpdir"
	ocilayout "go.podman.io/image/v5/oci/layout"
	"go.podman.io/image/v5/transports"
	"go.podman.io/image/v5/types"
	"go.podman.io/storage/pkg/archive"
)

// Reader manages the temp directory that the OCI archive is untarred to and the
// manifest of the images. It allows listing its contents and accessing
// individual images with less overhead than creating image references individually
// (because the archive is untarred only once).
type Reader struct {
	manifest      *imgspecv1.Index
	tempDirectory string // May contain escaping symlinks, so it SHOULD NOT be used for direct filesystem accesses. Use root instead.
	root          *os.Root
	path          string // The original, user-specified path
}

// NewReader returns a Reader for src.
// The caller should call .Close() on the returned object.
func NewReader(ctx context.Context, sys *types.SystemContext, src string) (*Reader, error) {
	return newReader(ctx, sys, src, src, ociArchiveReference{})
}

// NewReaderForReference creates a Reader from a Reader-independent ImageReference,
// which must be from oci/archive.Transport, and returns a variant of that reference
// bound to the new Reader so subsequent reads reuse the unpacked archive.
// The caller should call .Close() on the returned Reader.
func NewReaderForReference(ctx context.Context, sys *types.SystemContext, ref types.ImageReference) (*Reader, types.ImageReference, error) {
	standalone, ok := ref.(ociArchiveReference)
	if !ok {
		return nil, nil, fmt.Errorf("internal error: NewReaderForReference called for a non-oci-archive ImageReference %s", transports.ImageName(ref))
	}
	if standalone.archiveReader != nil {
		return nil, nil, fmt.Errorf("internal error: NewReaderForReference called for a reader-bound reference %s", standalone.StringWithinTransport())
	}

	reader, err := newReader(ctx, sys, standalone.file, standalone.resolvedFile, standalone)
	if err != nil {
		return nil, nil, err
	}
	succeeded := false
	defer func() {
		if !succeeded {
			reader.Close()
		}
	}()

	readerRef, err := newReference(standalone.file, standalone.image, standalone.sourceIndex, reader, nil)
	if err != nil {
		return nil, nil, err
	}
	succeeded = true
	return reader, readerRef, nil
}

func newReader(ctx context.Context, sys *types.SystemContext, userPath, resolvedPath string, ref ociArchiveReference) (*Reader, error) {
	arch, err := os.Open(resolvedPath)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, ArchiveFileNotFoundError{ref: ref, path: resolvedPath}
		}
		return nil, err
	}
	defer arch.Close()

	tempDir, err := tmpdir.MkDirBigFileTemp(sys, "oci")
	if err != nil {
		return nil, fmt.Errorf("creating temp directory: %w", err)
	}
	succeeded := false
	defer func() {
		if !succeeded {
			os.RemoveAll(tempDir)
		}
	}()

	root, err := os.OpenRoot(tempDir)
	if err != nil {
		return nil, err
	}
	defer func() {
		if !succeeded {
			root.Close()
		}
	}()

	// TODO: This can take quite some time, and should ideally be cancellable using a context.Context.
	if err := archive.NewDefaultArchiver().Untar(arch, tempDir, &archive.TarOptions{NoLchown: true}); err != nil {
		return nil, fmt.Errorf("untarring file %q: %w", tempDir, err)
	}

	indexJSON, err := root.Open(imgspecv1.ImageIndexFile)
	if err != nil {
		return nil, err
	}
	defer indexJSON.Close()

	manifest := &imgspecv1.Index{}
	if err := json.NewDecoder(indexJSON).Decode(manifest); err != nil {
		return nil, err
	}

	succeeded = true
	return &Reader{
		manifest:      manifest,
		tempDirectory: tempDir,
		root:          root,
		path:          userPath,
	}, nil
}

// layoutReference returns a confined oci/layout private.ImageReference pointing
// at the manifest selected by ref within the reader's unpacked directory.
func (r *Reader) layoutReference(ref ociArchiveReference) (private.ImageReference, error) {
	layoutReader := ocilayout.NewReaderWithRoot(r.root)
	var (
		layoutRef types.ImageReference
		err       error
	)
	if ref.sourceIndex != -1 {
		layoutRef, err = layoutReader.NewIndexReference(r.tempDirectory, ref.sourceIndex)
	} else {
		layoutRef, err = layoutReader.NewReference(r.tempDirectory, ref.image)
	}
	if err != nil {
		return nil, err
	}
	privateRef, ok := layoutRef.(private.ImageReference)
	if !ok {
		return nil, errors.New("internal error: oci/layout does not implement private.ImageReference")
	}
	return privateRef, nil
}

// ListResult wraps an image reference and its manifest descriptor from Reader.List.
type ListResult struct {
	Reference          types.ImageReference
	ManifestDescriptor imgspecv1.Descriptor
}

// List returns the list of image references and their manifest descriptors.
// The returned references are valid only until the Reader is closed.
func (r *Reader) List() ([]ListResult, error) {
	nameCounts := make(map[string]int, len(r.manifest.Manifests))
	for _, md := range r.manifest.Manifests {
		if refName := md.Annotations[imgspecv1.AnnotationRefName]; refName != "" {
			nameCounts[refName]++
		}
	}

	res := make([]ListResult, 0, len(r.manifest.Manifests))
	for i, md := range r.manifest.Manifests {
		refName := md.Annotations[imgspecv1.AnnotationRefName]
		index := -1
		if refName == "" || nameCounts[refName] > 1 {
			refName = ""
			index = i
		}
		ref, err := newReference(r.path, refName, index, r, nil)
		if err != nil {
			return nil, fmt.Errorf("error creating image reference: %w", err)
		}
		res = append(res, ListResult{
			Reference:          ref,
			ManifestDescriptor: md,
		})
	}
	return res, nil
}

// Close deletes temporary files and releases resources associated with the Reader.
func (r *Reader) Close() (retErr error) {
	if r.root != nil {
		if err := r.root.Close(); err != nil {
			defer func() {
				if retErr == nil {
					retErr = err
				}
			}()
		}
	}
	return os.RemoveAll(r.tempDirectory)
}
