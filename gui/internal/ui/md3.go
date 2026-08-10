package ui

import (
	"fmt"
	"image"
	"image/color"
	"math"
	"strconv"
	"strings"

	"gioui.org/layout"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/unit"
	"gioui.org/widget"
	"gioui.org/widget/material"
)

// md3Scheme is the desktop dark color scheme derived from the music2bb seed.
// Names mirror Material Design 3 color roles so component styling stays
// consistent even though Gio currently ships Material 2 widgets.
var (
	colorBackground       = color.NRGBA{R: 18, G: 18, B: 23, A: 255}
	colorSurface          = color.NRGBA{R: 18, G: 18, B: 23, A: 255}
	colorSurfaceLow       = color.NRGBA{R: 27, G: 27, B: 32, A: 255}
	colorSurfaceContainer = color.NRGBA{R: 31, G: 31, B: 37, A: 255}
	colorSurfaceHigh      = color.NRGBA{R: 42, G: 42, B: 48, A: 255}
	colorOutline          = color.NRGBA{R: 143, G: 143, B: 153, A: 255}
	colorOutlineVariant   = color.NRGBA{R: 69, G: 70, B: 79, A: 255}
	colorOnSurface        = color.NRGBA{R: 229, G: 225, B: 233, A: 255}
	colorOnSurfaceVariant = color.NRGBA{R: 199, G: 197, B: 208, A: 255}
	colorPrimary          = color.NRGBA{R: 188, G: 195, B: 255, A: 255}
	colorOnPrimary        = color.NRGBA{R: 34, G: 43, B: 100, A: 255}
	colorPrimaryContainer = color.NRGBA{R: 58, G: 67, B: 124, A: 255}
	colorOnPrimaryCont    = color.NRGBA{R: 222, G: 224, B: 255, A: 255}
	colorSecondaryCont    = color.NRGBA{R: 68, G: 70, B: 89, A: 255}
	colorOnSecondaryCont  = color.NRGBA{R: 225, G: 225, B: 249, A: 255}
	colorTertiary         = color.NRGBA{R: 255, G: 176, B: 202, A: 255}
	colorError            = color.NRGBA{R: 255, G: 180, B: 171, A: 255}
	colorErrorContainer   = color.NRGBA{R: 147, G: 0, B: 10, A: 255}
	colorOnErrorContainer = color.NRGBA{R: 255, G: 218, B: 214, A: 255}

	// Compatibility aliases keep feature layouts focused on behavior while
	// routing their colors through the MD3 role system.
	colorPanel  = colorSurfaceLow
	colorPanel2 = colorSurfaceHigh
	colorBorder = colorOutlineVariant
	colorMuted  = colorOnSurfaceVariant
	colorAccent = colorPrimary
	colorWarn   = colorTertiary
	colorDanger = colorError
)

type buttonKind uint8

const (
	buttonFilled buttonKind = iota
	buttonTonal
	buttonOutlined
	buttonText
	buttonDanger
)

func (a *App) md3Button(gtx layout.Context, clickable *widget.Clickable, label string, kind buttonKind) layout.Dimensions {
	style := material.Button(a.theme, clickable, label)
	style.CornerRadius = unit.Dp(20)
	style.Inset = layout.Inset{Top: unit.Dp(11), Right: unit.Dp(20), Bottom: unit.Dp(11), Left: unit.Dp(20)}
	style.Background, style.Color = colorPrimary, colorOnPrimary
	switch kind {
	case buttonTonal:
		style.Background, style.Color = colorSecondaryCont, colorOnSecondaryCont
	case buttonOutlined:
		style.Background, style.Color = color.NRGBA{}, colorPrimary
	case buttonText:
		style.Background, style.Color = color.NRGBA{}, colorPrimary
		style.Inset.Left, style.Inset.Right = unit.Dp(12), unit.Dp(12)
	case buttonDanger:
		style.Background, style.Color = colorErrorContainer, colorOnErrorContainer
	}
	dims := style.Layout(gtx)
	if kind == buttonOutlined {
		return widget.Border{
			Color: colorOutline,
			Width: unit.Dp(1), CornerRadius: unit.Dp(20),
		}.Layout(gtx, func(layout.Context) layout.Dimensions { return dims })
	}
	return dims
}

func roundedSurface(gtx layout.Context, bg color.NRGBA, radius unit.Dp, border color.NRGBA, width unit.Dp, content layout.Widget) layout.Dimensions {
	dims := layout.Stack{}.Layout(gtx,
		layout.Expanded(func(gtx layout.Context) layout.Dimensions {
			r := image.Rectangle{Max: gtx.Constraints.Min}
			paint.FillShape(gtx.Ops, bg, clip.UniformRRect(r, gtx.Dp(radius)).Op(gtx.Ops))
			return layout.Dimensions{Size: gtx.Constraints.Min}
		}),
		layout.Stacked(content),
	)
	if width > 0 {
		return widget.Border{Color: border, Width: width, CornerRadius: radius}.Layout(gtx, func(layout.Context) layout.Dimensions {
			return dims
		})
	}
	return dims
}

func (a *App) applyThemeColor(value string) error {
	primary, err := parseThemeColor(value)
	if err != nil {
		return err
	}
	colorPrimary = primary
	colorOnPrimary = readableOn(primary)
	colorPrimaryContainer = blend(colorBackground, primary, 0.42)
	colorOnPrimaryCont = colorOnSurface
	colorSecondaryCont = blend(colorBackground, primary, 0.26)
	colorOnSecondaryCont = colorOnSurface
	colorAccent = primary
	a.theme.Palette.ContrastBg = primary
	a.theme.Palette.ContrastFg = colorOnPrimary
	return nil
}

func (a *App) applyThemeMode() {
	dark := a.themeMode.Value == "dark" || (a.themeMode.Value == "system" && systemPrefersDark())
	if dark {
		colorBackground = color.NRGBA{R: 18, G: 18, B: 23, A: 255}
		colorSurface = colorBackground
		colorSurfaceLow = color.NRGBA{R: 27, G: 27, B: 32, A: 255}
		colorSurfaceContainer = color.NRGBA{R: 31, G: 31, B: 37, A: 255}
		colorSurfaceHigh = color.NRGBA{R: 42, G: 42, B: 48, A: 255}
		colorOutline = color.NRGBA{R: 143, G: 143, B: 153, A: 255}
		colorOutlineVariant = color.NRGBA{R: 69, G: 70, B: 79, A: 255}
		colorOnSurface = color.NRGBA{R: 229, G: 225, B: 233, A: 255}
		colorOnSurfaceVariant = color.NRGBA{R: 199, G: 197, B: 208, A: 255}
		colorTertiary = color.NRGBA{R: 255, G: 176, B: 202, A: 255}
		colorError = color.NRGBA{R: 255, G: 180, B: 171, A: 255}
		colorErrorContainer = color.NRGBA{R: 147, G: 0, B: 10, A: 255}
		colorOnErrorContainer = color.NRGBA{R: 255, G: 218, B: 214, A: 255}
	} else {
		colorBackground = color.NRGBA{R: 251, G: 248, B: 255, A: 255}
		colorSurface = colorBackground
		colorSurfaceLow = color.NRGBA{R: 244, G: 241, B: 248, A: 255}
		colorSurfaceContainer = color.NRGBA{R: 239, G: 236, B: 244, A: 255}
		colorSurfaceHigh = color.NRGBA{R: 232, G: 229, B: 237, A: 255}
		colorOutline = color.NRGBA{R: 113, G: 111, B: 121, A: 255}
		colorOutlineVariant = color.NRGBA{R: 198, G: 195, B: 205, A: 255}
		colorOnSurface = color.NRGBA{R: 28, G: 27, B: 32, A: 255}
		colorOnSurfaceVariant = color.NRGBA{R: 73, G: 70, B: 79, A: 255}
		colorTertiary = color.NRGBA{R: 125, G: 82, B: 96, A: 255}
		colorError = color.NRGBA{R: 186, G: 26, B: 26, A: 255}
		colorErrorContainer = color.NRGBA{R: 255, G: 218, B: 214, A: 255}
		colorOnErrorContainer = color.NRGBA{R: 65, G: 0, B: 2, A: 255}
	}
	colorPanel = colorSurfaceLow
	colorPanel2 = colorSurfaceHigh
	colorBorder = colorOutlineVariant
	colorMuted = colorOnSurfaceVariant
	colorWarn = colorTertiary
	colorDanger = colorError
	a.theme.Palette.Bg = colorBackground
	a.theme.Palette.Fg = colorOnSurface
	if err := a.applyThemeColor(a.themeColor.Text()); err != nil {
		_ = a.applyThemeColor("#BCC3FF")
	}
	a.appliedThemeMode = a.themeMode.Value
}

func parseThemeColor(value string) (color.NRGBA, error) {
	value = strings.TrimPrefix(strings.TrimSpace(value), "#")
	if len(value) != 6 {
		return color.NRGBA{}, fmt.Errorf("theme color must use 6 hex digits")
	}
	parsed, err := strconv.ParseUint(value, 16, 32)
	if err != nil {
		return color.NRGBA{}, fmt.Errorf("parse theme color: %w", err)
	}
	return color.NRGBA{R: byte(parsed >> 16), G: byte(parsed >> 8), B: byte(parsed), A: 255}, nil
}

func readableOn(c color.NRGBA) color.NRGBA {
	dark := color.NRGBA{R: 28, G: 28, B: 32, A: 255}
	light := color.NRGBA{R: 255, G: 255, B: 255, A: 255}
	if contrastRatio(c, dark) >= contrastRatio(c, light) {
		return dark
	}
	return light
}

func contrastRatio(a, b color.NRGBA) float64 {
	la, lb := relativeLuminance(a), relativeLuminance(b)
	if la < lb {
		la, lb = lb, la
	}
	return (la + 0.05) / (lb + 0.05)
}

func relativeLuminance(c color.NRGBA) float64 {
	channel := func(value uint8) float64 {
		normalized := float64(value) / 255
		if normalized <= 0.04045 {
			return normalized / 12.92
		}
		return pow((normalized+0.055)/1.055, 2.4)
	}
	return 0.2126*channel(c.R) + 0.7152*channel(c.G) + 0.0722*channel(c.B)
}

func pow(base, exponent float64) float64 {
	return math.Pow(base, exponent)
}

func blend(base, accent color.NRGBA, ratio float64) color.NRGBA {
	return color.NRGBA{
		R: uint8(float64(base.R)*(1-ratio) + float64(accent.R)*ratio),
		G: uint8(float64(base.G)*(1-ratio) + float64(accent.G)*ratio),
		B: uint8(float64(base.B)*(1-ratio) + float64(accent.B)*ratio),
		A: 255,
	}
}

func (a *App) setThemeSliders(primary color.NRGBA) {
	a.themeRed.Value = float32(primary.R) / 255
	a.themeGreen.Value = float32(primary.G) / 255
	a.themeBlue.Value = float32(primary.B) / 255
}

func (a *App) applyThemeSliders() {
	primary := color.NRGBA{
		R: byte(a.themeRed.Value*255 + .5),
		G: byte(a.themeGreen.Value*255 + .5),
		B: byte(a.themeBlue.Value*255 + .5),
		A: 255,
	}
	_ = a.applyThemeColor(fmt.Sprintf("#%02X%02X%02X", primary.R, primary.G, primary.B))
	a.themeColor.SetText(fmt.Sprintf("#%02X%02X%02X", primary.R, primary.G, primary.B))
}

func (a *App) themeSlider(gtx layout.Context, label string, value *widget.Float, channel color.NRGBA) layout.Dimensions {
	before := value.Value
	return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			labelStyle := material.Caption(a.theme, label)
			labelStyle.Color = colorOnSurfaceVariant
			return layout.Inset{Right: unit.Dp(12)}.Layout(gtx, labelStyle.Layout)
		}),
		layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
			gtx.Constraints.Min.X = gtx.Constraints.Max.X
			style := material.Slider(a.theme, value)
			style.Color = channel
			dims := style.Layout(gtx)
			if before != value.Value {
				a.applyThemeSliders()
			}
			return dims
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			valueStyle := material.Caption(a.theme, fmt.Sprintf("%3d", int(value.Value*255+.5)))
			valueStyle.Color = colorOnSurface
			return layout.Inset{Left: unit.Dp(12)}.Layout(gtx, valueStyle.Layout)
		}),
	)
}
