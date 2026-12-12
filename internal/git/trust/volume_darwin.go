package trust

import (
	"fmt"
	"sync"
	"syscall"
	"unsafe"

	"github.com/ebitengine/purego"
)

// attrlist is getattrlist's struct attrlist.
type attrlist struct {
	bitmapCount, _               uint16
	common, vol, dir, file, fork uint32
}

const (
	attrBitMapCount = 5
	attrVolInfo     = 0x80000000
	attrVolUUID     = 0x00040000
)

var (
	getattrlistOnce sync.Once
	getattrlist     func(path *byte, list *attrlist, buf unsafe.Pointer, size uintptr, options uint32) int32
)

// volume names the volume path is on by the UUID the volume carries,
// which it keeps from one mount to the next: the device number is given
// at each mount, and the startup disk's data volume can get another at a
// restart. A volume that tells no UUID is named by its device number,
// dev, so its repositories are asked about again when it is mounted
// again.
func volume(path string, dev uint64) string {
	getattrlistOnce.Do(func() {
		defer func() { recover() }() // no getattrlist: device numbers
		purego.RegisterLibFunc(&getattrlist, purego.RTLD_DEFAULT, "getattrlist")
	})
	p, err := syscall.BytePtrFromString(path)
	if getattrlist == nil || err != nil {
		return fmt.Sprint(dev)
	}
	list := attrlist{bitmapCount: attrBitMapCount, vol: attrVolInfo | attrVolUUID}
	// The length of what is returned, then the UUID.
	var buf struct {
		length uint32
		uuid   [16]byte
	}
	if getattrlist(p, &list, unsafe.Pointer(&buf), unsafe.Sizeof(buf), 0) != 0 || buf.length < uint32(unsafe.Sizeof(buf)) || buf.uuid == [16]byte{} {
		return fmt.Sprint(dev)
	}
	return fmt.Sprintf("u%x", buf.uuid)
}
