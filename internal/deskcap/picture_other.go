//go:build !windows

package deskcap

func resetLive() {}

func Release() {}

// MotionPicture is the live desktop. Other systems keep sending JPEG.
func MotionPicture(maxW, maxH int) (Picture, error) {
	raw, err := MotionJPEG(maxW, maxH)
	if err != nil || len(raw) == 0 {
		return Picture{}, err
	}
	return Picture{Codec: "jpeg", Data: raw, W: maxW, H: maxH}, nil
}
