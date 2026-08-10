package ui

import (
	"image/color"
	"testing"
)

func TestReadableOnChoosesHigherContrastForeground(t *testing.T) {
	for _, background := range []color.NRGBA{
		{R: 0x67, G: 0x50, B: 0xA4, A: 0xff},
		{R: 0xFF, G: 0xE0, B: 0x00, A: 0xff},
		{R: 0x20, G: 0x20, B: 0x20, A: 0xff},
	} {
		foreground := readableOn(background)
		if ratio := contrastRatio(background, foreground); ratio < 4.5 {
			t.Fatalf("contrast ratio %.2f for %#v on %#v", ratio, foreground, background)
		}
	}
}
