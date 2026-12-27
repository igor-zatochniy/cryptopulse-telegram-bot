package cards

import (
	"bytes"
	"compress/zlib"
	"encoding/binary"
	"hash/crc32"
	"image"
)

// encodePNG пише непрозоре зображення без підбору фільтрів. Стандартний encoder пробує для кожного рядка п'ять фільтрів
// і витрачає на це більше, ніж на саме стиснення, а рівні кольори картки однаково добре стискаються без них.
func encodePNG(img *image.RGBA) ([]byte, error) {
	width, height := img.Rect.Dx(), img.Rect.Dy()
	header := binary.BigEndian.AppendUint32(nil, uint32(width))
	header = binary.BigEndian.AppendUint32(header, uint32(height))
	header = append(header, 8, 2, 0, 0, 0) // 8 біт на канал, RGB, без черезрядковості

	var data bytes.Buffer
	compressor, err := zlib.NewWriterLevel(&data, 2)
	if err != nil {
		return nil, err
	}
	row := make([]byte, 1+3*width) // перший байт — «без фільтра»
	for y := range height {
		pixels := img.Pix[y*img.Stride : y*img.Stride+4*width]
		for from, to := 0, 1; from < len(pixels); from, to = from+4, to+3 {
			row[to], row[to+1], row[to+2] = pixels[from], pixels[from+1], pixels[from+2]
		}
		if _, err := compressor.Write(row); err != nil {
			return nil, err
		}
	}
	if err := compressor.Close(); err != nil {
		return nil, err
	}

	output := make([]byte, 0, data.Len()+64)
	output = append(output, "\x89PNG\r\n\x1a\n"...)
	for _, chunk := range []struct {
		name string
		data []byte
	}{{"IHDR", header}, {"IDAT", data.Bytes()}, {"IEND", nil}} {
		output = binary.BigEndian.AppendUint32(output, uint32(len(chunk.data)))
		start := len(output)
		output = append(append(output, chunk.name...), chunk.data...)
		output = binary.BigEndian.AppendUint32(output, crc32.ChecksumIEEE(output[start:]))
	}
	return output, nil
}
