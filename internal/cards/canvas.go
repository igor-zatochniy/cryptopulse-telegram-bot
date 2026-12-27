package cards

import (
	"image"
	"image/color"
	"image/draw"
	"math"

	"golang.org/x/image/vector"
)

// scale — пікселів зображення на одну одиницю макета: 346 одиниць дають 1038 пікселів, як на екрані з щільністю 3x.
const scale = 3

type point struct{ x, y float64 }

type pathOp struct {
	kind byte
	args [3]point
}

// path — контури в пікселях зображення.
type path struct{ ops []pathOp }

func (p *path) moveTo(a point)       { p.ops = append(p.ops, pathOp{'M', [3]point{a}}) }
func (p *path) lineTo(a point)       { p.ops = append(p.ops, pathOp{'L', [3]point{a}}) }
func (p *path) quadTo(a, b point)    { p.ops = append(p.ops, pathOp{'Q', [3]point{a, b}}) }
func (p *path) cubeTo(a, b, c point) { p.ops = append(p.ops, pathOp{'C', [3]point{a, b, c}}) }

func (p *path) polygon(points ...point) {
	p.moveTo(points[0])
	for _, next := range points[1:] {
		p.lineTo(next)
	}
	p.lineTo(points[0])
}

// circle обходить коло в тому самому напрямку, що й відрізки stroke; hole — у протилежному, щоб вирізати отвір.
func (p *path) circle(center point, radius float64, hole bool) {
	// Відхилення хорди від кола — менше ніж 0,1 пікселя, тому кутів не видно на колі будь-якого розміру.
	steps := max(12, int(math.Ceil(math.Pi*math.Sqrt(5*radius))))
	ring := make([]point, steps)
	for i := range ring {
		angle := 2 * math.Pi * float64(i) / float64(steps)
		if !hole {
			angle = -angle
		}
		ring[i] = point{center.x + radius*math.Cos(angle), center.y + radius*math.Sin(angle)}
	}
	p.polygon(ring...)
}

// stroke будує ламану з круглими кінцями та згинами. Усі частини мають один напрямок обходу, тому перекриття не вирізаються.
func (p *path) stroke(points []point, width float64) {
	half := width / 2
	for i, current := range points {
		p.circle(current, half, false)
		if i == 0 {
			continue
		}
		previous := points[i-1]
		length := math.Hypot(current.x-previous.x, current.y-previous.y)
		if length == 0 {
			continue
		}
		nx, ny := -(current.y-previous.y)/length*half, (current.x-previous.x)/length*half
		p.polygon(
			point{previous.x + nx, previous.y + ny}, point{current.x + nx, current.y + ny},
			point{current.x - nx, current.y - ny}, point{previous.x - nx, previous.y - ny},
		)
	}
}

func (p *path) bounds() image.Rectangle {
	minX, minY, maxX, maxY := math.Inf(1), math.Inf(1), math.Inf(-1), math.Inf(-1)
	for _, op := range p.ops {
		count := 1
		switch op.kind {
		case 'Q':
			count = 2
		case 'C':
			count = 3
		}
		for _, a := range op.args[:count] {
			minX, maxX = min(minX, a.x), max(maxX, a.x)
			minY, maxY = min(minY, a.y), max(maxY, a.y)
		}
	}
	if minX > maxX {
		return image.Rectangle{}
	}
	return image.Rect(int(math.Floor(minX)), int(math.Floor(minY)), int(math.Ceil(maxX))+1, int(math.Ceil(maxY))+1)
}

func (p *path) rasterize(area image.Rectangle) *vector.Rasterizer {
	raster := vector.NewRasterizer(area.Dx(), area.Dy())
	x := func(a point) float32 { return float32(a.x - float64(area.Min.X)) }
	y := func(a point) float32 { return float32(a.y - float64(area.Min.Y)) }
	for _, op := range p.ops {
		a, b, c := op.args[0], op.args[1], op.args[2]
		switch op.kind {
		case 'M':
			raster.MoveTo(x(a), y(a))
		case 'L':
			raster.LineTo(x(a), y(a))
		case 'Q':
			raster.QuadTo(x(a), y(a), x(b), y(b))
		case 'C':
			raster.CubeTo(x(a), y(a), x(b), y(b), x(c), y(c))
		}
	}
	return raster
}

// canvas малює в координатах макета; clip обмежує графік, щоб лінія не заходила на підписи.
type canvas struct {
	pixels *image.RGBA
	clip   image.Rectangle
}

func newCanvas(width, height float64, background color.NRGBA) *canvas {
	bounds := image.Rect(0, 0, int(width*scale), int(height*scale))
	pixels := image.NewRGBA(bounds)
	draw.Draw(pixels, bounds, image.NewUniform(background), image.Point{}, draw.Src)
	return &canvas{pixels: pixels, clip: bounds}
}

func (c *canvas) withClip(x0, y0, x1, y1 float64, paint func()) {
	previous := c.clip
	c.clip = previous.Intersect(image.Rect(int(x0*scale), int(y0*scale), int(x1*scale), int(y1*scale)))
	paint()
	c.clip = previous
}

func (c *canvas) fill(shape path, ink color.NRGBA) {
	area := shape.bounds()
	visible := area.Intersect(c.clip)
	if visible.Empty() {
		return
	}
	if visible == area {
		shape.rasterize(area).Draw(c.pixels, area, image.NewUniform(ink), image.Point{})
		return
	}
	// Rasterizer сам не обрізає контур по межах зображення, тому частково видимі форми йдуть через маску.
	mask := image.NewAlpha(area)
	shape.rasterize(area).Draw(mask, area, image.Opaque, image.Point{})
	draw.DrawMask(c.pixels, visible, image.NewUniform(ink), image.Point{}, mask, visible.Min, draw.Over)
}

// glowScale — у скільки разів менша маска свічення: у розмитій формі дрібних деталей немає, а роботи менше в 16 разів.
const glowScale = 4

// glow малює розмиту копію контуру: стандартне відхилення sigma задано в одиницях макета.
func (c *canvas) glow(shape path, sigma float64, ink color.NRGBA) {
	small := path{ops: make([]pathOp, len(shape.ops))}
	for i, op := range shape.ops {
		for j, a := range op.args {
			op.args[j] = point{a.x / glowScale, a.y / glowScale}
		}
		small.ops[i] = op
	}
	sigma = sigma * scale / glowScale
	area := small.bounds().Inset(-int(math.Ceil(sigma*3)) - 1)
	target := image.Rectangle{Min: area.Min.Mul(glowScale), Max: area.Max.Mul(glowScale)}.Intersect(c.clip)
	if target.Empty() {
		return
	}
	mask := image.NewAlpha(area)
	small.rasterize(area).Draw(mask, area, image.Opaque, image.Point{})
	blur(mask, sigma)
	c.blendEnlarged(mask, target, ink)
}

// blendEnlarged накладає колір через збільшену в glowScale разів маску, згладжуючи її між сусідніми точками.
func (c *canvas) blendEnlarged(mask *image.Alpha, target image.Rectangle, ink color.NRGBA) {
	const unit = 2 * glowScale
	width, height := mask.Rect.Dx(), mask.Rect.Dy()
	// position дає номер точки маски зліва та частку правої, у частках unit; точки маски стоять у центрах своїх клітинок.
	position := func(pixel, origin, count int) (int, int) {
		offset := 2*(pixel-origin*glowScale) + 1 - glowScale
		if offset < 0 {
			return 0, 0
		}
		if offset/unit >= count-1 {
			return count - 2, unit
		}
		return offset / unit, offset % unit
	}
	ink32 := [3]int{int(ink.R), int(ink.G), int(ink.B)}
	for y := target.Min.Y; y < target.Max.Y; y++ {
		top, down := position(y, mask.Rect.Min.Y, height)
		upper := mask.Pix[top*mask.Stride:][:width]
		lower := mask.Pix[(top+1)*mask.Stride:][:width]
		pixels := c.pixels.Pix[c.pixels.PixOffset(target.Min.X, y):]
		for x := target.Min.X; x < target.Max.X; x++ {
			left, right := position(x, mask.Rect.Min.X, width)
			value := (int(upper[left])*(unit-right)+int(upper[left+1])*right)*(unit-down) +
				(int(lower[left])*(unit-right)+int(lower[left+1])*right)*down
			if value == 0 {
				continue
			}
			opacity := value * int(ink.A)
			const full = 255 * 255 * unit * unit
			pixel := pixels[4*(x-target.Min.X):][:3]
			for i, channel := range ink32 {
				old := int(pixel[i])
				pixel[i] = uint8(old + ((channel-old)*opacity+sign(channel-old)*full/2)/full)
			}
		}
	}
}

func sign(value int) int {
	if value < 0 {
		return -1
	}
	return 1
}

// blur наближає розмиття Гауса трьома проходами середнього по вікну; час не залежить від радіуса.
func blur(mask *image.Alpha, sigma float64) {
	radius := int(math.Round(math.Sqrt(4*sigma*sigma+1)/2 - 0.5))
	if radius < 1 {
		return
	}
	width, height := mask.Rect.Dx(), mask.Rect.Dy()
	line := make([]uint8, max(width, height))
	for range 3 {
		for y := range height {
			boxBlur(mask.Pix[y*mask.Stride:], line, width, 1, radius)
		}
		for x := range width {
			boxBlur(mask.Pix[x:], line, height, mask.Stride, radius)
		}
	}
}

func boxBlur(pixels, line []uint8, count, stride, radius int) {
	for i := range count {
		line[i] = pixels[i*stride]
	}
	window := 2*radius + 1
	sum := 0
	for i := 0; i <= radius && i < count; i++ {
		sum += int(line[i])
	}
	for i := range count {
		pixels[i*stride] = uint8((sum + window/2) / window)
		if next := i + radius + 1; next < count {
			sum += int(line[next])
		}
		if previous := i - radius; previous >= 0 {
			sum -= int(line[previous])
		}
	}
}

func scaled(points []point) []point {
	result := make([]point, len(points))
	for i, p := range points {
		result[i] = point{p.x * scale, p.y * scale}
	}
	return result
}

func strokePath(width float64, points ...point) path {
	var shape path
	shape.stroke(scaled(points), width*scale)
	return shape
}

func (c *canvas) line(ink color.NRGBA, width float64, points ...point) {
	c.fill(strokePath(width, points...), ink)
}

func (c *canvas) rect(x0, y0, x1, y1 float64, ink color.NRGBA) {
	var shape path
	shape.polygon(point{x0 * scale, y0 * scale}, point{x1 * scale, y0 * scale}, point{x1 * scale, y1 * scale}, point{x0 * scale, y1 * scale})
	c.fill(shape, ink)
}

func (c *canvas) dashes(y, x0, x1, width, dash, gap float64, ink color.NRGBA) {
	for x := x0; x < x1; x += dash + gap {
		c.rect(x, y-width/2, min(x+dash, x1), y+width/2, ink)
	}
}

func (c *canvas) dot(x, y, radius float64, ink color.NRGBA) {
	var shape path
	shape.circle(point{x * scale, y * scale}, radius*scale, false)
	c.fill(shape, ink)
}

func (c *canvas) ring(x, y, radius, width float64, ink color.NRGBA) {
	var shape path
	center := point{x * scale, y * scale}
	shape.circle(center, (radius+width/2)*scale, false)
	shape.circle(center, (radius-width/2)*scale, true)
	c.fill(shape, ink)
}

func withAlpha(ink color.NRGBA, opacity float64) color.NRGBA {
	ink.A = uint8(math.Round(255 * opacity))
	return ink
}

// mix повертає непрозорий колір: share від ink, решта від base.
func mix(ink, base color.NRGBA, share float64) color.NRGBA {
	blend := func(a, b uint8) uint8 { return uint8(float64(a)*share + float64(b)*(1-share) + 0.5) }
	return color.NRGBA{blend(ink.R, base.R), blend(ink.G, base.G), blend(ink.B, base.B), 0xff}
}
