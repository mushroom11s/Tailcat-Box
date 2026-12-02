//go:build !windows

package deskcap

import "image"

// grabFor scales after the platform grab. Windows scales in GDI instead.
func grabFor(maxW, maxH int) (image.Image, error) {
	img, err := grab()
	if err != nil {
		return nil, err
	}
	return fit(img, maxW, maxH), nil
}
