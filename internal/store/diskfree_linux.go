//go:build linux

package store

import "syscall"

// freeDisk is the space a normal user can still write in the file system of
// dir, in bytes. Blocks are counted in fragments of f_frsize, not in the
// I/O size Bsize.
func freeDisk(dir string) (uint64, error) {
	var st syscall.Statfs_t
	if err := syscall.Statfs(dir, &st); err != nil {
		return 0, err
	}
	return uint64(st.Bavail) * uint64(st.Frsize), nil
}
