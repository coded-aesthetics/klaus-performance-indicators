//go:build !darwin

package display

type Bounds struct{ X, Y, W, H int }

func GetDisplayBounds(index int) (Bounds, bool) {
	return Bounds{}, false
}
