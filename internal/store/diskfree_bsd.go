//go:build darwin || freebsd

package store

import "syscall"

// freeDisk is the space a normal user can still write in the file system of
// dir, in bytes.
func freeDisk(dir string) (uint64, error) {
	var st syscall.Statfs_t
	if err := syscall.Statfs(dir, &st); err != nil {
		return 0, err
	}
	return uint64(st.Bavail) * uint64(st.Bsize), nil
}
