//go:build !linux

package wizard

import "errors"

// osStatFS is not implemented outside Linux; the disk check reports the
// free space as unknown. Flowalyzer's container image runs on Linux.
func osStatFS(string) (DiskStats, error) {
	return DiskStats{}, errors.ErrUnsupported
}
