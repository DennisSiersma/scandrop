package main

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"image"
	"image/color"
	_ "image/jpeg"
	"os"
	"path/filepath"
	"strings"
	"time"
)

func isJPEG(b []byte) bool { return len(b) > 3 && b[0] == 0xFF && b[1] == 0xD8 }
func isPDF(b []byte) bool  { return bytes.HasPrefix(b, []byte("%PDF")) }

func extFor(b []byte) string {
	switch {
	case isJPEG(b):
		return ".jpg"
	case isPDF(b):
		return ".pdf"
	case bytes.HasPrefix(b, []byte("II*\x00")) || bytes.HasPrefix(b, []byte("MM\x00*")):
		return ".tif"
	case bytes.HasPrefix(b, []byte("\x89PNG")):
		return ".png"
	}
	return ".bin"
}

// jfifDPI reads the density from the JFIF header, if it says dots per inch.
func jfifDPI(b []byte) int {
	if len(b) < 20 || !isJPEG(b) {
		return 0
	}
	if b[2] != 0xFF || b[3] != 0xE0 || string(b[6:11]) != "JFIF\x00" {
		return 0
	}
	units := b[13]
	x := int(binary.BigEndian.Uint16(b[14:16]))
	switch units {
	case 1:
		return x
	case 2:
		return int(float64(x)*2.54 + 0.5)
	}
	return 0
}

type pdfImage struct {
	data       []byte
	w, h       int
	colorSpace string
	dpi        int
}

func newPDFImage(data []byte, fallbackDPI int) (*pdfImage, error) {
	cfg, _, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	cs := "/DeviceRGB"
	switch cfg.ColorModel {
	case color.GrayModel, color.Gray16Model:
		cs = "/DeviceGray"
	case color.CMYKModel:
		cs = "/DeviceCMYK"
	}
	dpi := jfifDPI(data)
	if dpi < 50 || dpi > 2400 {
		dpi = fallbackDPI
	}
	if dpi <= 0 {
		dpi = 300
	}
	return &pdfImage{data: data, w: cfg.Width, h: cfg.Height, colorSpace: cs, dpi: dpi}, nil
}

// buildPDF wraps JPEG pages in a PDF without re-encoding them.
func buildPDF(pages [][]byte, fallbackDPI int) ([]byte, error) {
	var imgs []*pdfImage
	for i, p := range pages {
		img, err := newPDFImage(p, fallbackDPI)
		if err != nil {
			return nil, fmt.Errorf("pagina %d is geen leesbare JPEG: %w", i+1, err)
		}
		imgs = append(imgs, img)
	}
	var buf bytes.Buffer
	offsets := []int{0}
	startObj := func() int {
		offsets = append(offsets, buf.Len())
		n := len(offsets) - 1
		fmt.Fprintf(&buf, "%d 0 obj\n", n)
		return n
	}
	buf.WriteString("%PDF-1.4\n%\xE2\xE3\xCF\xD3\n")

	// 1: catalog, 2: pages, then per page: page, content, image
	pageObj := func(i int) int { return 3 + i*3 }

	startObj()
	buf.WriteString("<< /Type /Catalog /Pages 2 0 R >>\nendobj\n")
	startObj()
	var kids []string
	for i := range imgs {
		kids = append(kids, fmt.Sprintf("%d 0 R", pageObj(i)))
	}
	fmt.Fprintf(&buf, "<< /Type /Pages /Count %d /Kids [%s] >>\nendobj\n", len(imgs), strings.Join(kids, " "))

	for i, img := range imgs {
		wPt := float64(img.w) * 72 / float64(img.dpi)
		hPt := float64(img.h) * 72 / float64(img.dpi)
		pObj, cObj, iObj := pageObj(i), pageObj(i)+1, pageObj(i)+2

		startObj()
		fmt.Fprintf(&buf, "<< /Type /Page /Parent 2 0 R /MediaBox [0 0 %.2f %.2f] /Resources << /XObject << /Im0 %d 0 R >> >> /Contents %d 0 R >>\nendobj\n",
			wPt, hPt, iObj, cObj)
		_ = pObj

		content := fmt.Sprintf("q\n%.2f 0 0 %.2f 0 0 cm\n/Im0 Do\nQ\n", wPt, hPt)
		startObj()
		fmt.Fprintf(&buf, "<< /Length %d >>\nstream\n%sendstream\nendobj\n", len(content), content)

		startObj()
		decode := ""
		if img.colorSpace == "/DeviceCMYK" {
			decode = " /Decode [1 0 1 0 1 0 1 0]"
		}
		fmt.Fprintf(&buf, "<< /Type /XObject /Subtype /Image /Width %d /Height %d /ColorSpace %s /BitsPerComponent 8 /Filter /DCTDecode%s /Length %d >>\nstream\n",
			img.w, img.h, img.colorSpace, decode, len(img.data))
		buf.Write(img.data)
		buf.WriteString("\nendstream\nendobj\n")
	}

	xref := buf.Len()
	fmt.Fprintf(&buf, "xref\n0 %d\n0000000000 65535 f \n", len(offsets))
	for _, off := range offsets[1:] {
		fmt.Fprintf(&buf, "%010d 00000 n \n", off)
	}
	fmt.Fprintf(&buf, "trailer\n<< /Size %d /Root 1 0 R >>\nstartxref\n%d\n%%%%EOF\n", len(offsets), xref)
	return buf.Bytes(), nil
}

// uniquePath returns dir/base+ext, adding -2, -3 ... when the name is taken.
func uniquePath(dir, base, ext string) string {
	p := filepath.Join(dir, base+ext)
	for i := 2; ; i++ {
		if _, err := os.Stat(p); os.IsNotExist(err) {
			return p
		}
		p = filepath.Join(dir, fmt.Sprintf("%s-%d%s", base, i, ext))
	}
}

// writeAtomic writes to a hidden temp file first, so sync tools and
// watchers never see a half-written scan.
func writeAtomic(path string, data []byte) error {
	tmp := filepath.Join(filepath.Dir(path), "."+filepath.Base(path)+".part")
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}

func scanBaseName(t time.Time) string {
	return "Scan " + t.Format("2006-01-02 15.04.05")
}

// saveScan writes the pages and returns the files it created.
func saveScan(folder string, format string, pages [][]byte, dpi int, when time.Time) ([]string, error) {
	if err := os.MkdirAll(folder, 0o755); err != nil {
		return nil, fmt.Errorf("map %s kan niet worden aangemaakt: %w", folder, err)
	}
	base := scanBaseName(when)

	allJPEG := true
	for _, p := range pages {
		if !isJPEG(p) {
			allJPEG = false
		}
	}

	if format == "pdf" && allJPEG {
		pdf, err := buildPDF(pages, dpi)
		if err == nil {
			path := uniquePath(folder, base, ".pdf")
			if err := writeAtomic(path, pdf); err != nil {
				return nil, err
			}
			return []string{path}, nil
		}
		// val terug op losse bestanden, zodat de scan nooit verloren gaat
	}

	var files []string
	for i, p := range pages {
		name := base
		if len(pages) > 1 {
			name = fmt.Sprintf("%s p%d", base, i+1)
		}
		path := uniquePath(folder, name, extFor(p))
		if err := writeAtomic(path, p); err != nil {
			return files, err
		}
		files = append(files, path)
	}
	return files, nil
}
