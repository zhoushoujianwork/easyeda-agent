package app

import (
	"bytes"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func imageOpts(pages string) datasheetOptions {
	opts := defaultDatasheetOpts()
	opts.pages, opts.image, opts.dpi = pages, true, datasheetDefaultDPI
	return opts
}

func readPNG(t *testing.T, path string) image.Image {
	t.Helper()
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	img, err := png.Decode(f)
	if err != nil {
		t.Fatal(err)
	}
	return img
}

func darkPixels(img image.Image, area image.Rectangle) int {
	n := 0
	for y := area.Min.Y; y < area.Max.Y; y++ {
		for x := area.Min.X; x < area.Max.X; x++ {
			if color.GrayModel.Convert(img.At(x, y)).(color.Gray).Y < 128 {
				n++
			}
		}
	}
	return n
}

// #527: a pinout drawn as a picture has no text; the page itself is rendered.
func TestLibDatasheetRendersPagesToPNG(t *testing.T) {
	fetches := 0
	deps := testDatasheetDeps(t, minimalPDF(testDatasheetPages), &fetches)
	opts := imageOpts("1,3")
	opts.outDir = filepath.Join(t.TempDir(), "手册 图")
	out, err := runLibDatasheet("C5349953", opts, deps)
	if err != nil {
		t.Fatal(err)
	}
	images := out["images"].([]datasheetImage)
	if out["mode"] != "images" || len(images) != 2 || images[0].Page != 1 || images[1].Page != 3 {
		t.Fatalf("out = %#v", out)
	}
	for _, img := range images {
		if !filepath.IsAbs(img.Path) || filepath.Dir(img.Path) != opts.outDir || filepath.Base(img.Path) != fmt.Sprintf("C5349953-p%d-150dpi.png", img.Page) {
			t.Fatalf("path = %q", img.Path)
		}
		got := readPNG(t, img.Path)
		// Letter at 150 DPI, with the text at the top of the page and nothing below it.
		if b := got.Bounds(); b.Dx() != 1275 || b.Dy() < 1650 || b.Dy() > 1651 || img.Width != b.Dx() || img.Height != b.Dy() {
			t.Fatalf("size = %v, reported %dx%d", b, img.Width, img.Height)
		}
		if top, rest := darkPixels(got, image.Rect(0, 0, 1275, 250)), darkPixels(got, image.Rect(0, 250, 1275, 1650)); top < 200 || rest != 0 {
			t.Fatalf("page %d: %d dark pixels at the top, %d below", img.Page, top, rest)
		}
	}
	if entries, _ := os.ReadDir(opts.outDir); len(entries) != 2 {
		t.Fatalf("temporary files left behind: %v", entries)
	}
	if fetches != 1 {
		t.Fatalf("fetches = %d; the cached PDF should be reused", fetches)
	}
}

func TestLibDatasheetRendersEncryptedAndScannedPDF(t *testing.T) {
	encrypted := encryptPDFForTest(t, minimalPDF([][]string{{"CH224Q PD sink"}}), "", "owner-secret")
	fetches := 0
	deps := testDatasheetDeps(t, encrypted, &fetches)
	out, err := runLibDatasheet("C1", imageOpts("1"), deps)
	if err != nil {
		t.Fatalf("owner-password PDF: %v", err)
	}
	if n := darkPixels(readPNG(t, out["images"].([]datasheetImage)[0].Path), image.Rect(0, 0, 1275, 1650)); n < 100 {
		t.Fatalf("encrypted page rendered blank (%d dark pixels)", n)
	}

	deps.fetch = func(string) ([]byte, error) { return scannedPDF(612, 792), nil } // same cache directory: the renderer is compiled once
	out, err = runLibDatasheet("C2", imageOpts("1"), deps)
	if err != nil {
		t.Fatalf("scanned PDF: %v", err)
	}
	if out["textPages"] != 0 || !strings.Contains(out["warning"].(string), "--image") {
		t.Fatalf("scanned PDF should point at --image: %#v", out)
	}
	if n := darkPixels(readPNG(t, out["images"].([]datasheetImage)[0].Path), image.Rect(0, 0, 1275, 1650)); n < 100000 {
		t.Fatalf("scanned page rendered blank (%d dark pixels)", n)
	}
}

func TestRenderDatasheetPagesReportsPasswordAndCapsSize(t *testing.T) {
	sharedCache := t.TempDir()
	locked := encryptPDFForTest(t, minimalPDF([][]string{{"secret"}}), "open-me", "owner-secret")
	if _, err := renderDatasheetPages(locked, "C1", []int{1}, 150, t.TempDir(), sharedCache); err == nil || !strings.Contains(err.Error(), "needs a password") {
		t.Fatalf("want password error, got %v", err)
	}
	if entries, _ := os.ReadDir(filepath.Join(sharedCache, "renderer")); len(entries) == 0 {
		t.Fatal("the compiled renderer was not cached")
	}
	images, err := renderDatasheetPages(scannedPDF(7200, 3600), "C1", []int{1}, 300, t.TempDir(), sharedCache)
	if err != nil {
		t.Fatal(err)
	}
	if images[0].Width != datasheetMaxImagePixels || images[0].DPI != 40 {
		t.Fatalf("a 100-inch page should be drawn at a lower DPI: %+v", images[0])
	}
}

func TestLibDatasheetImageRejectsBadInput(t *testing.T) {
	fetches := 0
	deps := testDatasheetDeps(t, minimalPDF(make([][]string, 8)), &fetches)
	noPages, lowDPI, tooMany, noImage := imageOpts(""), imageOpts("1"), imageOpts("1-7"), defaultDatasheetOpts()
	lowDPI.dpi = 10
	noImage.pages, noImage.outDir = "1", "x"
	for want, opts := range map[string]datasheetOptions{"needs --pages": noPages, "--dpi must be": lowDPI, "at most 6 pages": tooMany, "only applies with --image": noImage} {
		if _, err := runLibDatasheet("C1", opts, deps); err == nil || !strings.Contains(err.Error(), want) {
			t.Fatalf("want %q, got %v", want, err)
		}
	}
}

func TestLoadDatasheetPDFRefetchesDamagedCacheAndRefusesAChangedFile(t *testing.T) {
	fetches := 0
	body := minimalPDF(testDatasheetPages)
	deps := testDatasheetDeps(t, body, &fetches)
	dir, _ := deps.cacheDir()
	doc, _, err := loadDatasheet(dir, datasheetPart{LCSC: "C1", URL: "https://atta.szlcsc.com/x.pdf"}, false, deps)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "C1.pdf"), []byte("%PDF damaged"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got, err := loadDatasheetPDF(dir, doc, deps.fetch); err != nil || !bytes.Equal(got, body) {
		t.Fatalf("damaged cache: %v", err)
	}
	other := func(string) ([]byte, error) { return []byte("%PDF other"), nil }
	if _, err := loadDatasheetPDF(dir, doc, other); err == nil || !strings.Contains(err.Error(), "--refresh") {
		t.Fatalf("want a changed-file error, got %v", err)
	}
}

// scannedPDF is one page of width×height points holding only a black bitmap.
func scannedPDF(width, height int) []byte {
	content := fmt.Sprintf("q %d 0 0 %d 0 0 cm /Im0 Do Q", width/2, height/2)
	objs := []string{
		"<< /Type /Catalog /Pages 2 0 R >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		fmt.Sprintf("<< /Type /Page /Parent 2 0 R /MediaBox [0 0 %d %d] /Resources << /XObject << /Im0 5 0 R >> >> /Contents 4 0 R >>", width, height),
		fmt.Sprintf("<< /Length %d >>\nstream\n%s\nendstream", len(content), content),
		"<< /Type /XObject /Subtype /Image /Width 1 /Height 1 /ColorSpace /DeviceGray /BitsPerComponent 8 /Length 1 >>\nstream\n\x00\nendstream",
	}
	var b bytes.Buffer
	b.WriteString("%PDF-1.4\n")
	offsets := make([]int, len(objs))
	for i, o := range objs {
		offsets[i] = b.Len()
		fmt.Fprintf(&b, "%d 0 obj\n%s\nendobj\n", i+1, o)
	}
	xref := b.Len()
	fmt.Fprintf(&b, "xref\n0 %d\n0000000000 65535 f \n", len(objs)+1)
	for _, off := range offsets {
		fmt.Fprintf(&b, "%010d 00000 n \n", off)
	}
	fmt.Fprintf(&b, "trailer\n<< /Size %d /Root 1 0 R >>\nstartxref\n%d\n%%%%EOF\n", len(objs)+1, xref)
	return b.Bytes()
}
