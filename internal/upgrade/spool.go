// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

package upgrade

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"strings"
)

// The spool belongs to the unprivileged gateway, which can replace anything
// inside it, for example swap spool/inbox for a symlink to a host directory
// or put a FIFO where the package should be. The root updater therefore
// reaches spool files only through an os.Root on the spool directory
// (symlinks cannot lead outside it), opens them without blocking, accepts
// only regular files, and never follows a symlink when changing ownership.

// spoolRel is a layout constant relative to SpoolDir.
func spoolRel(name string) (string, error) {
	rel, ok := strings.CutPrefix(name, SpoolDir+"/")
	if !ok {
		return "", fmt.Errorf("%s is not in the spool", name)
	}
	return rel, nil
}

// openSpoolFile opens a regular file in the spool for reading.
func (d Dir) openSpoolFile(name string) (*os.File, error) {
	rel, err := spoolRel(name)
	if err != nil {
		return nil, err
	}
	root, err := os.OpenRoot(d.Path(SpoolDir))
	if err != nil {
		return nil, err
	}
	defer root.Close()
	f, err := root.OpenFile(rel, os.O_RDONLY|oNonblock, 0)
	if err != nil {
		return nil, err
	}
	fi, err := f.Stat()
	if err == nil && !fi.Mode().IsRegular() {
		err = fmt.Errorf("%s is not a regular file", path.Base(name))
	}
	if err != nil {
		f.Close()
		return nil, err
	}
	return f, nil
}

// readSpoolFile reads at most limit bytes of a regular file in the spool.
func (d Dir) readSpoolFile(name string, limit int64) ([]byte, error) {
	f, err := d.openSpoolFile(name)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(b)) > limit {
		return nil, fmt.Errorf("%s is larger than %d bytes", path.Base(name), limit)
	}
	return b, nil
}

// removeSpoolFile removes a file in the spool (a symlink itself, never its target).
func (d Dir) removeSpoolFile(name string) {
	rel, err := spoolRel(name)
	if err != nil {
		return
	}
	root, err := os.OpenRoot(d.Path(SpoolDir))
	if err != nil {
		return
	}
	defer root.Close()
	_ = root.Remove(rel)
}

// prepareSpool creates spool/ and spool/inbox/ and, when owner >= 0, hands
// both to the gateway's uid. A spool/inbox that is not a directory (say a
// symlink the gateway left there) is replaced.
func (d Dir) prepareSpool(owner int) error {
	spool := d.Path(SpoolDir)
	if err := os.MkdirAll(spool, 0o700); err != nil {
		return err
	}
	if owner >= 0 {
		if err := os.Lchown(spool, owner, owner); err != nil {
			return err
		}
	}
	rel, err := spoolRel(InboxDir)
	if err != nil {
		return err
	}
	root, err := os.OpenRoot(spool)
	if err != nil {
		return err
	}
	defer root.Close()
	if fi, err := root.Lstat(rel); err == nil && !fi.IsDir() {
		if err := root.Remove(rel); err != nil {
			return err
		}
	}
	if err := root.Mkdir(rel, 0o700); err != nil && !errors.Is(err, fs.ErrExist) {
		return err
	}
	if owner >= 0 {
		return root.Lchown(rel, owner, owner)
	}
	return nil
}
