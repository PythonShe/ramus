package trust

import (
	"fmt"
	"syscall"
)

// volume names the file system path is on by the ID statfs gives it,
// which ext4 and btrfs take from the volume, so that it holds from one
// mount to the next: btrfs gives a subvolume another device number at
// each mount. A file system whose ID is none (tmpfs) is named by its
// device number, dev.
func volume(path string, dev uint64) string {
	var st syscall.Statfs_t
	if syscall.Statfs(path, &st) != nil || st.Fsid.X__val == [2]int32{} {
		return fmt.Sprint(dev)
	}
	return fmt.Sprintf("f%08x%08x", uint32(st.Fsid.X__val[0]), uint32(st.Fsid.X__val[1]))
}
