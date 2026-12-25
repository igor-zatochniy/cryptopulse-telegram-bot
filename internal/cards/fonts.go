package cards

import (
	_ "embed"
	"fmt"
	"math"
	"sync"

	"golang.org/x/image/font"
	"golang.org/x/image/font/sfnt"
	"golang.org/x/image/math/fixed"
)

// Шрифти за ліцензією SIL OFL 1.1 (тексти поруч) скорочені до латиниці, кирилиці, цифр і потрібних знаків.
var (
	//go:embed fonts/Unbounded-Medium.ttf
	unboundedMediumTTF []byte
	//go:embed fonts/Unbounded-Bold.ttf
	unboundedBoldTTF []byte
	//go:embed fonts/Manrope-Bold.ttf
	manropeBoldTTF []byte
)

type typeface struct {
	font *sfnt.Font
	// Частки розміру шрифту: потрібні, щоб поставити рядок так само, як це робить CSS line-height.
	ascent, descent float64
}

type typefaces struct{ displayMedium, displayBold, text typeface }

var loadTypefaces = sync.OnceValues(func() (typefaces, error) {
	var loaded typefaces
	for _, item := range []struct {
		target *typeface
		data   []byte
	}{
		{&loaded.displayMedium, unboundedMediumTTF},
		{&loaded.displayBold, unboundedBoldTTF},
		{&loaded.text, manropeBoldTTF},
	} {
		parsed, err := sfnt.Parse(item.data)
		if err != nil {
			return typefaces{}, fmt.Errorf("parse card font: %w", err)
		}
		const ppem = 1000
		metrics, err := parsed.Metrics(nil, fixed.I(ppem), font.HintingNone)
		if err != nil {
			return typefaces{}, fmt.Errorf("read card font metrics: %w", err)
		}
		*item.target = typeface{
			font:    parsed,
			ascent:  fixedToFloat(metrics.Ascent) / ppem,
			descent: fixedToFloat(metrics.Descent) / ppem,
		}
	}
	return loaded, nil
})

func fixedToFloat(value fixed.Int26_6) float64 { return float64(value) / 64 }

// textStyle описує рядок у координатах макета; spacing — міжлітерний інтервал у частках розміру.
type textStyle struct {
	face    typeface
	size    float64
	spacing float64
}

// layout викликає place для кожного гліфа й повертає ширину рядка. Одиниці — пікселі зображення.
func (s textStyle) layout(text string, place func(glyph sfnt.GlyphIndex, x float64) error) (float64, error) {
	var buffer sfnt.Buffer
	ppem := fixed.Int26_6(math.Round(s.size * scale * 64))
	x := 0.0
	var previous sfnt.GlyphIndex
	for i, char := range []rune(text) {
		glyph, err := s.face.font.GlyphIndex(&buffer, char)
		if err != nil {
			return 0, err
		}
		if glyph == 0 {
			return 0, fmt.Errorf("card font has no glyph for %q", char)
		}
		if i > 0 {
			if kern, err := s.face.font.Kern(&buffer, previous, glyph, ppem, font.HintingNone); err == nil {
				x += fixedToFloat(kern)
			}
		}
		if place != nil {
			if err := place(glyph, x); err != nil {
				return 0, err
			}
		}
		advance, err := s.face.font.GlyphAdvance(&buffer, glyph, ppem, font.HintingNone)
		if err != nil {
			return 0, err
		}
		x += fixedToFloat(advance) + s.spacing*s.size*scale
		previous = glyph
	}
	return x, nil
}

// outline будує контур рядка з базовою лінією в точці (x, y).
func (s textStyle) outline(text string, x, y float64) (path, float64, error) {
	var result path
	var buffer sfnt.Buffer
	ppem := fixed.Int26_6(math.Round(s.size * scale * 64))
	width, err := s.layout(text, func(glyph sfnt.GlyphIndex, offset float64) error {
		segments, err := s.face.font.LoadGlyph(&buffer, glyph, ppem, nil)
		if err != nil {
			return err
		}
		at := func(p fixed.Point26_6) point {
			return point{x*scale + offset + fixedToFloat(p.X), y*scale + fixedToFloat(p.Y)}
		}
		for _, segment := range segments {
			switch segment.Op {
			case sfnt.SegmentOpMoveTo:
				result.moveTo(at(segment.Args[0]))
			case sfnt.SegmentOpLineTo:
				result.lineTo(at(segment.Args[0]))
			case sfnt.SegmentOpQuadTo:
				result.quadTo(at(segment.Args[0]), at(segment.Args[1]))
			case sfnt.SegmentOpCubeTo:
				result.cubeTo(at(segment.Args[0]), at(segment.Args[1]), at(segment.Args[2]))
			}
		}
		return nil
	})
	return result, width / scale, err
}
