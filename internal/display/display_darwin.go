package display

// #cgo LDFLAGS: -framework CoreGraphics
// #include <CoreGraphics/CoreGraphics.h>
import "C"

// Bounds holds the screen-space origin and size of a display.
type Bounds struct {
	X, Y, W, H int
}

// GetDisplayBounds returns the bounds of the display at the given index,
// where 0 is the primary display and 1+ are secondaries in system order.
// Returns false if the index is out of range or the display list can't be read.
func GetDisplayBounds(index int) (Bounds, bool) {
	const maxDisplays = 8
	var ids [maxDisplays]C.CGDirectDisplayID
	var count C.uint32_t

	if C.CGGetActiveDisplayList(C.uint32_t(maxDisplays), &ids[0], &count) != C.kCGErrorSuccess {
		return Bounds{}, false
	}

	n := int(count)
	if n == 0 {
		return Bounds{}, false
	}

	// Reorder so primary display is always index 0.
	mainID := C.CGMainDisplayID()
	ordered := make([]C.CGDirectDisplayID, 0, n)
	for i := 0; i < n; i++ {
		if ids[i] == mainID {
			ordered = append([]C.CGDirectDisplayID{ids[i]}, ordered...)
		} else {
			ordered = append(ordered, ids[i])
		}
	}

	if index < 0 || index >= len(ordered) {
		return Bounds{}, false
	}

	r := C.CGDisplayBounds(ordered[index])
	return Bounds{
		X: int(r.origin.x),
		Y: int(r.origin.y),
		W: int(r.size.width),
		H: int(r.size.height),
	}, true
}
