package wizard

import "syscall"

// osStatFS reads file system usage with statfs(2).
func osStatFS(path string) (DiskStats, error) {
	var st syscall.Statfs_t
	if err := syscall.Statfs(path, &st); err != nil {
		return DiskStats{}, err
	}
	bsize := uint64(st.Bsize) //nolint:gosec // The block size is positive.
	return DiskStats{TotalBytes: st.Blocks * bsize, FreeBytes: st.Bavail * bsize}, nil
}
