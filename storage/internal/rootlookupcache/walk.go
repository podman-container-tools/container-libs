package rootlookupcache

import "io/fs"

type readDirFS struct {
	fs.FS
	cache *Cache
	start string
}

// Stat makes sure the Stat is called on the root
// rather than using an Open-based fallback.
// https://cs.opensource.google/go/go/+/refs/tags/go1.27.4:src/io/fs/stat.go;l=25
func (r readDirFS) Stat(name string) (fs.FileInfo, error) {
	return fs.Stat(r.FS, name)
}

// ReadDir implements an optimization to reuse the cached
// parent when opening a directory to read its contents.
// https://cs.opensource.google/go/go/+/refs/tags/go1.27.4:src/os/root.go;l=389
func (r readDirFS) ReadDir(name string) ([]fs.DirEntry, error) {
	// When we're at the start, we do not want the optimization
	// because it could cause the walk to start from a subroot,
	// which could break valid relative symlinks targeting
	// outside of that subroot.
	if name == r.start {
		return fs.ReadDir(r.FS, name)
	}

	parent, base, err := r.cache.PreparePath(name)
	if err != nil {
		return nil, err
	}

	return fs.ReadDir(parent.FS(), base)
}

// WalkDir walks the filesystem starting at the given root.
// It uses a custom ReadDirFS implementation to optimize the walk by
// reusing the cached parent when opening a directory to read its contents.
func (c *Cache) WalkDir(start string, fn fs.WalkDirFunc) error {
	return fs.WalkDir(readDirFS{FS: c.root.FS(), cache: c, start: start}, start, fn)
}
