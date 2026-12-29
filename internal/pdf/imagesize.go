package pdf

import (
	"bytes"
	"fmt"
	"image"
)

// maxImagePixels bounds the bitmaps that are decoded into memory: a PNG of a
// few kilobytes can declare a picture of many gigabytes.
const maxImagePixels = 100_000_000

// CheckImageSize reads the header of a PNG or GIF file and fails when the
// decoded picture would be unreasonably large.
func CheckImageSize(data []byte) error {
	cfg, _, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return err
	}
	if int64(cfg.Width)*int64(cfg.Height) > maxImagePixels {
		return fmt.Errorf("image is too large (%dx%d pixels)", cfg.Width, cfg.Height)
	}
	return nil
}
