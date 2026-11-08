package main

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"os"
)

func fillRect(img *image.RGBA, x, y, w, h int, c color.Color) {
	draw.Draw(img, image.Rect(x, y, x+w, y+h), &image.Uniform{C: c}, image.Point{}, draw.Src)
}

func main() {
	const size = 256
	img := image.NewRGBA(image.Rect(0, 0, size, size))
	bg := color.RGBA{R: 15, G: 155, B: 142, A: 255}
	white := color.RGBA{R: 255, G: 255, B: 255, A: 255}
	draw.Draw(img, img.Bounds(), &image.Uniform{C: bg}, image.Point{}, draw.Src)

	fillRect(img, 104, 62, 48, 14, white)
	fillRect(img, 62, 84, 132, 16, white)
	fillRect(img, 74, 108, 108, 92, white)
	fillRect(img, 96, 126, 10, 54, bg)
	fillRect(img, 123, 126, 10, 54, bg)
	fillRect(img, 150, 126, 10, 54, bg)

	var pngBuf bytes.Buffer
	if err := png.Encode(&pngBuf, img); err != nil {
		panic(err)
	}
	if err := os.MkdirAll("build/windows", 0o755); err != nil {
		panic(err)
	}
	if err := os.WriteFile("build/appicon.png", pngBuf.Bytes(), 0o644); err != nil {
		panic(err)
	}
	if err := writeICO("build/windows/icon.ico", pngBuf.Bytes()); err != nil {
		panic(err)
	}
	fmt.Println("图标已生成: build/appicon.png, build/windows/icon.ico")
}

func writeICO(path string, pngData []byte) error {
	var buf bytes.Buffer
	_ = binary.Write(&buf, binary.LittleEndian, uint16(0))
	_ = binary.Write(&buf, binary.LittleEndian, uint16(1))
	_ = binary.Write(&buf, binary.LittleEndian, uint16(1))
	buf.Write([]byte{0, 0, 0, 0})
	_ = binary.Write(&buf, binary.LittleEndian, uint16(1))
	_ = binary.Write(&buf, binary.LittleEndian, uint16(32))
	_ = binary.Write(&buf, binary.LittleEndian, uint32(len(pngData)))
	_ = binary.Write(&buf, binary.LittleEndian, uint32(22))
	buf.Write(pngData)
	return os.WriteFile(path, buf.Bytes(), 0o644)
}
