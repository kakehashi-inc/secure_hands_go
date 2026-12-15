package storage

import (
	"context"
	"errors"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"

	"secure_hands/app/modules"
	"secure_hands/app/modules/security"
)

// Directories of the local storage below the data directory.
const (
	// BlobsDir holds the objects at "<k[0:2]>/<k[2:4]>/<k>".
	BlobsDir = "blobs"
	// UploadsDir holds one temporary file per upload in progress, named by
	// the public ID of its session.
	UploadsDir = "tmp/uploads"
	// importPrefix starts the names of the temporary directories of an
	// import below tmp.
	importPrefix = "import-"
)

// Local keeps the objects in the data directory. Every path is opened
// through an os.Root on the data directory, so that no name can lead out of
// it. Directories are created with mode 0700 and files with mode 0600.
type Local struct {
	dir  string
	root *os.Root
}

// OpenLocal opens the local storage of the data directory dataDir and
// creates its directories when they are missing.
func OpenLocal(dataDir string) (*Local, error) {
	for _, d := range []string{BlobsDir, UploadsDir} {
		if err := security.MkdirPrivate(filepath.Join(dataDir, filepath.FromSlash(d))); err != nil {
			return nil, err
		}
	}
	root, err := os.OpenRoot(dataDir)
	if err != nil {
		return nil, err
	}
	return &Local{dir: dataDir, root: root}, nil
}

// Close releases the data directory.
func (l *Local) Close() error {
	return l.root.Close()
}

// localObject is an object file opened for reading.
type localObject struct {
	*os.File
	size int64
}

func (o *localObject) Size() int64 { return o.size }

// objectName returns the name of the object with key below the data
// directory, or ErrNotExist for a key of the wrong form.
func objectName(key string) (string, error) {
	if !ValidObjectKey(key) {
		return "", ErrNotExist
	}
	return path.Join(BlobsDir, ObjectPath(key)), nil
}

// Open opens the object with key for reading.
func (l *Local) Open(_ context.Context, key string) (Object, error) {
	name, err := objectName(key)
	if err != nil {
		return nil, err
	}
	f, err := l.root.Open(name)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, ErrNotExist
	}
	if err != nil {
		return nil, err
	}
	fi, err := f.Stat()
	if err != nil {
		_ = f.Close()
		return nil, err
	}
	return &localObject{File: f, size: fi.Size()}, nil
}

// Exists reports whether the object with key is present.
func (l *Local) Exists(key string) (bool, error) {
	name, err := objectName(key)
	if err != nil {
		return false, nil
	}
	_, err = l.root.Stat(name)
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	return err == nil, err
}

// Delete removes the object with key; a missing object is not an error.
func (l *Local) Delete(_ context.Context, key string) error {
	name, err := objectName(key)
	if err != nil {
		return nil
	}
	if err := l.root.Remove(name); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return nil
}

// Free returns the number of bytes that the current user can still write
// to the file system of the data directory.
func (l *Local) Free() (int64, error) {
	n, err := modules.FreeDiskBytes(l.dir)
	if err != nil {
		return 0, err
	}
	return int64(min(n, 1<<62)), nil
}

// uploadName returns the name of the temporary file of the upload id below
// the data directory, or ErrNotExist for an id that is not a single path
// element.
func uploadName(id string) (string, error) {
	if id == "" || id == "." || id == ".." || strings.ContainsAny(id, `/\`) {
		return "", ErrNotExist
	}
	return path.Join(UploadsDir, id), nil
}

// CreateUpload creates the empty temporary file of the upload id; an
// existing file is kept.
func (l *Local) CreateUpload(id string) error {
	name, err := uploadName(id)
	if err != nil {
		return err
	}
	f, err := l.root.OpenFile(name, os.O_WRONLY|os.O_CREATE, 0o600)
	if err != nil {
		return err
	}
	return f.Close()
}

// WriteUpload writes the bytes of r at offset of the temporary file of the
// upload id and returns how many bytes it wrote. The file must exist; a
// full disk is ErrNoSpace.
func (l *Local) WriteUpload(id string, offset int64, r io.Reader) (int64, error) {
	name, err := uploadName(id)
	if err != nil {
		return 0, err
	}
	f, err := l.root.OpenFile(name, os.O_WRONLY, 0)
	if errors.Is(err, fs.ErrNotExist) {
		return 0, ErrNotExist
	}
	if err != nil {
		return 0, err
	}
	n, err := io.Copy(io.NewOffsetWriter(f, offset), r)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if errors.Is(err, syscall.ENOSPC) {
		err = ErrNoSpace
	}
	return n, err
}

// OpenUpload opens the temporary file of the upload id for reading.
func (l *Local) OpenUpload(id string) (*os.File, error) {
	name, err := uploadName(id)
	if err != nil {
		return nil, err
	}
	f, err := l.root.Open(name)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, ErrNotExist
	}
	return f, err
}

// CommitUpload makes the temporary file of the upload id the object with
// key: it flushes the file to the disk, moves it to the place of the object
// and flushes the directory that now holds it.
func (l *Local) CommitUpload(id, key string) error {
	name, err := uploadName(id)
	if err != nil {
		return err
	}
	target, err := objectName(key)
	if err != nil {
		return errors.New("storage: invalid object key")
	}
	f, err := l.root.OpenFile(name, os.O_RDWR, 0)
	if errors.Is(err, fs.ErrNotExist) {
		return ErrNotExist
	}
	if err != nil {
		return err
	}
	err = f.Sync()
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return err
	}
	dir := path.Dir(target)
	if err := l.root.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	if err := l.root.Rename(name, target); err != nil {
		return err
	}
	return l.syncDir(dir)
}

// syncDir flushes the entries of the directory name to the disk. Windows
// has no such operation on directories; the call does nothing there.
func (l *Local) syncDir(name string) error {
	if runtime.GOOS == "windows" {
		return nil
	}
	d, err := l.root.Open(name)
	if err != nil {
		return err
	}
	err = d.Sync()
	if cerr := d.Close(); err == nil {
		err = cerr
	}
	return err
}

// RemoveUpload removes the temporary file of the upload id; a missing file
// is not an error.
func (l *Local) RemoveUpload(id string) error {
	name, err := uploadName(id)
	if err != nil {
		return nil
	}
	if err := l.root.Remove(name); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return nil
}

// ListUploads returns the names of the temporary files of uploads.
func (l *Local) ListUploads() ([]string, error) {
	entries, err := fs.ReadDir(l.root.FS(), UploadsDir)
	if err != nil {
		return nil, err
	}
	var out []string
	for _, e := range entries {
		out = append(out, e.Name())
	}
	return out, nil
}

// StatUpload returns the file information of the temporary file of the
// upload id, or ErrNotExist.
func (l *Local) StatUpload(id string) (fs.FileInfo, error) {
	name, err := uploadName(id)
	if err != nil {
		return nil, err
	}
	fi, err := l.root.Stat(name)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, ErrNotExist
	}
	return fi, err
}

// ListObjects calls fn for every regular file below the blobs directory,
// in path order, until fn fails. The name of an object is its path below
// the data directory; Key is set only for a path of the form of an object
// ("blobs/<k[0:2]>/<k[2:4]>/<k>").
func (l *Local) ListObjects(ctx context.Context, fn func(ObjectInfo) error) error {
	return fs.WalkDir(l.root.FS(), BlobsDir, func(name string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if !d.Type().IsRegular() {
			return nil
		}
		fi, err := d.Info()
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		if err != nil {
			return err
		}
		info := ObjectInfo{Name: name, Size: fi.Size(), Modified: fi.ModTime()}
		if key := path.Base(name); ValidObjectKey(key) && name == path.Join(BlobsDir, ObjectPath(key)) {
			info.Key = key
		}
		return fn(info)
	})
}

// ListImports returns the names of the temporary directories of imports
// below tmp.
func (l *Local) ListImports() ([]string, error) {
	entries, err := fs.ReadDir(l.root.FS(), "tmp")
	if err != nil {
		return nil, err
	}
	var out []string
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), importPrefix) {
			out = append(out, e.Name())
		}
	}
	return out, nil
}

// RemoveImport removes the temporary directory name of an import below
// tmp; a name that is not one is left alone.
func (l *Local) RemoveImport(name string) error {
	if !strings.HasPrefix(name, importPrefix) || strings.ContainsAny(name, `/\`) {
		return nil
	}
	return l.root.RemoveAll(path.Join("tmp", name))
}

// RemoveImports removes the temporary directories of imports below tmp.
func (l *Local) RemoveImports() error {
	entries, err := fs.ReadDir(l.root.FS(), "tmp")
	if err != nil {
		return err
	}
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), importPrefix) {
			if err := l.root.RemoveAll(path.Join("tmp", e.Name())); err != nil {
				return err
			}
		}
	}
	return nil
}
