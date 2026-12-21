package backup

import (
	"archive/zip"
	"bufio"
	"bytes"
	"context"
	"database/sql"
	"fmt"
	"io"
	"os"
	"path"
	"strings"
)

// isZip tells a zipped backup from a plain JSON one by its first bytes: a
// file's header, or the end of the directory of an empty zip file.
func isZip(head []byte) bool {
	return bytes.Equal(head, []byte("PK\x03\x04")) || bytes.Equal(head, []byte("PK\x05\x06"))
}

// maxUnzipped limits how large a zipped backup may grow when unzipped, so a
// small, highly compressed file cannot fill the disk. JSON compresses about
// tenfold, so the largest upload the page takes unzips well within it.
var maxUnzipped int64 = 4 << 30

// ExportZip writes a backup of db to w as a zip archive that holds one file,
// the JSON backup, named entry.
func ExportZip(ctx context.Context, db *sql.DB, w io.Writer, meta Meta, entry string) (Summary, error) {
	archive := zip.NewWriter(w)
	file, err := archive.CreateHeader(&zip.FileHeader{Name: entry, Method: zip.Deflate, Modified: meta.Now.UTC()})
	if err != nil {
		return Summary{}, err
	}
	summary, err := Export(ctx, db, file, meta)
	if err != nil {
		return Summary{}, err
	}
	return summary, archive.Close()
}

// entryName is the name of the JSON file inside the zip file named name.
func entryName(name string) string { return strings.TrimSuffix(name, ".zip") + ".json" }

// openBackup returns the JSON backup r holds, unzipping it first if r is a
// zip file. A zip file is read from disk, since its directory is at its
// end: r is read in place if it is a file, and otherwise copied to dir
// first. close releases what openBackup used.
func openBackup(r io.Reader, dir string) (_ io.Reader, close func(), err error) {
	buffered := bufio.NewReader(r)
	if head, _ := buffered.Peek(4); !isZip(head) {
		return buffered, func() {}, nil
	}
	var cleanups []func()
	release := func() {
		for i := len(cleanups) - 1; i >= 0; i-- {
			cleanups[i]()
		}
	}
	defer func() {
		if err != nil {
			release()
		}
	}()

	var source io.ReaderAt
	var size int64
	if file, ok := r.(*os.File); ok && seekable(file) {
		info, err := file.Stat()
		if err != nil {
			return nil, nil, err
		}
		source, size = file, info.Size()
	} else {
		spool, err := os.CreateTemp(dir, uploadPattern)
		if err != nil {
			return nil, nil, err
		}
		cleanups = append(cleanups, func() {
			spool.Close()
			os.Remove(spool.Name())
		})
		if size, err = io.Copy(spool, buffered); err != nil {
			return nil, nil, fmt.Errorf("receive the backup: %w", err)
		}
		source = spool
	}

	archive, err := zip.NewReader(source, size)
	if err != nil {
		return nil, nil, invalidf("The file is not a zip file my-home can read: %v.", err)
	}
	var found []*zip.File
	for _, file := range archive.File {
		if !ignoredEntry(file.Name) {
			found = append(found, file)
		}
	}
	switch {
	case len(found) == 0:
		return nil, nil, invalidf("The zip file holds no backup.")
	case len(found) > 1:
		return nil, nil, invalidf("The zip file holds %d files. A backup's zip file holds only the backup.", len(found))
	}
	entry, err := found[0].Open()
	if err != nil {
		return nil, nil, invalidf("The backup in the zip file cannot be read: %v.", err)
	}
	cleanups = append(cleanups, func() { entry.Close() })
	return &limitedReader{r: entry, left: maxUnzipped}, release, nil
}

// ignoredEntry reports whether a zip entry is something other than the
// backup: a folder, or what macOS adds when it zips a file.
func ignoredEntry(name string) bool {
	base := path.Base(name)
	return strings.HasSuffix(name, "/") || strings.HasPrefix(name, "__MACOSX/") || strings.HasPrefix(base, "._") || base == ".DS_Store"
}

func seekable(file *os.File) bool {
	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() {
		return false
	}
	_, err = file.Seek(0, io.SeekStart)
	return err == nil
}

// limitedReader refuses to read more than left bytes.
type limitedReader struct {
	r    io.Reader
	left int64
}

func (l *limitedReader) Read(p []byte) (int, error) {
	if l.left <= 0 {
		// One byte more than the limit means the backup is too large;
		// exactly the limit is fine.
		var one [1]byte
		if n, _ := l.r.Read(one[:]); n == 0 {
			return 0, io.EOF
		}
		return 0, invalidf("The backup is larger than %d GB unzipped, which is more than my-home restores.", maxUnzipped>>30)
	}
	if int64(len(p)) > l.left {
		p = p[:l.left]
	}
	n, err := l.r.Read(p)
	l.left -= int64(n)
	return n, err
}
