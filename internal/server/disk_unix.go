//go:build linux || darwin

package server

import "golang.org/x/sys/unix"

func diskSpace(path string) (int64, int64, error) {
	var st unix.Statfs_t
	if err := unix.Statfs(path, &st); err != nil {
		return 0, 0, err
	}
	return int64(st.Blocks) * int64(st.Bsize), max(0, int64(st.Bavail)) * int64(st.Bsize), nil
}
