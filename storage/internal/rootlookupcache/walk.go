package rootlookupcache

import "io/fs"

type readDirFS struct {
	fs.FS
	cache *Cache
}

// Stat forwards to the embedded FS so fs.Stat doesn't fall back to Open.
// https://cs.opensource.google/go/go/+/refs/tags/go1.27.4:src/io/fs/stat.go;l=25
func (r readDirFS) Stat(name string) (fs.FileInfo, error) {
	return fs.Stat(r.FS, name)
}

// ReadDir implements an optimization to reuse the cached
// roots when opening a directory to read its contents.
// https://cs.opensource.google/go/go/+/refs/tags/go1.27.4:src/os/root.go;l=389
func (r readDirFS) ReadDir(name string) ([]fs.DirEntry, error) {
	dirRoot, err := r.cache.RootForDir(name)
	if err != nil {
		return nil, err
	}

	return fs.ReadDir(dirRoot.FS(), ".")
}

// WalkDir walks start (an fs.ValidPath relative to the cache's root) like
// fs.WalkDir, but reuses the cached roots to read directories.
func (c *Cache) WalkDir(start string, fn fs.WalkDirFunc) error {
	return fs.WalkDir(readDirFS{FS: c.root.FS(), cache: c}, start, fn)
}
