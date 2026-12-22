package app

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"image/png"
	"io"
	"math"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/klippa-app/go-pdfium"
	"github.com/klippa-app/go-pdfium/requests"
	"github.com/klippa-app/go-pdfium/webassembly"
	"github.com/tetratelabs/wazero"
	"github.com/tetratelabs/wazero/api"
	"github.com/tetratelabs/wazero/experimental"
)

// `lib datasheet --pages N --image` draws pages to PNG for agents that can read
// pictures: pinout drawings and scanned datasheets have no text to extract
// (#527). PDFium runs as an embedded WebAssembly module, so there is no cgo and
// no external tool to install on any platform. The module gets no file system:
// a vendor PDF is parsed inside the sandbox and only pixels come back.

const (
	datasheetMaxImagePages  = 6
	datasheetDefaultDPI     = 150
	datasheetMinDPI         = 72
	datasheetMaxDPI         = 300
	datasheetMaxImagePixels = 4000 // longest side; larger pages are drawn at a lower DPI
	datasheetRenderTimeout  = 90 * time.Second
)

// datasheetImage is one page rendered to a PNG file.
type datasheetImage struct {
	Page   int    `json:"page"`
	Path   string `json:"path"`
	Width  int    `json:"width"`
	Height int    `json:"height"`
	DPI    int    `json:"dpi"`
}

// loadDatasheetPDF returns the PDF bytes doc was extracted from: the cached file
// when it still has that hash, else a fresh download that must match it.
func loadDatasheetPDF(dir string, doc *datasheetDoc, fetch func(string) ([]byte, error)) ([]byte, error) {
	matches := func(body []byte) bool {
		sum := sha256.Sum256(body)
		return hex.EncodeToString(sum[:]) == doc.SHA256
	}
	if body, err := os.ReadFile(filepath.Join(dir, doc.LCSC+".pdf")); err == nil && matches(body) {
		return body, nil
	}
	body, err := fetch(firstNonEmpty(doc.PdfURL, doc.URL))
	if err != nil {
		return nil, err
	}
	if !matches(body) {
		return nil, errors.New("the online PDF changed since it was cached; run again with --refresh")
	}
	return body, nil
}

// renderDatasheetPages draws the 1-based pages of body and writes
// <name>-p<page>-<dpi>dpi.png files into outDir. Compiling the PDFium module takes
// several seconds, so the compiled form is kept in cacheDir for the next run.
func renderDatasheetPages(body []byte, name string, pages []int, dpi int, outDir, cacheDir string) (images []datasheetImage, err error) {
	ctx, cancel := context.WithTimeout(context.Background(), datasheetRenderTimeout)
	defer cancel()
	defer func() {
		if r := recover(); r != nil {
			images, err = nil, fmt.Errorf("cannot render the PDF: %v", r)
		}
		if err != nil && ctx.Err() != nil {
			err = fmt.Errorf("rendering took longer than %s; ask for fewer pages or a lower --dpi", datasheetRenderTimeout)
		}
	}()
	// The same features go-pdfium enables by default; a custom RuntimeConfig replaces its own.
	runtimeConfig := wazero.NewRuntimeConfig().WithCoreFeatures(api.CoreFeaturesV2 | experimental.CoreFeaturesExceptionHandling).WithCloseOnContextDone(true)
	if cache, cerr := wazero.NewCompilationCacheWithDir(filepath.Join(cacheDir, "renderer")); cerr == nil {
		defer cache.Close(context.Background())
		runtimeConfig = runtimeConfig.WithCompilationCache(cache)
	}
	pool, err := webassembly.Init(webassembly.Config{
		Context: ctx, MinIdle: 0, MaxIdle: 1, MaxTotal: 1,
		RuntimeConfig: runtimeConfig, FSConfig: wazero.NewFSConfig(), Stdout: io.Discard, Stderr: io.Discard,
	})
	if err != nil {
		return nil, fmt.Errorf("start the PDF renderer: %w", err)
	}
	defer pool.Close()
	instance, err := pool.GetInstance(30 * time.Second)
	if err != nil {
		return nil, fmt.Errorf("start the PDF renderer: %w", err)
	}
	defer instance.Close()
	doc, err := instance.OpenDocument(&requests.OpenDocument{File: &body})
	if err != nil {
		if strings.Contains(strings.ToLower(err.Error()), "password") {
			return nil, fmt.Errorf("the PDF needs a password to open; open datasheetUrl in a browser instead (%w)", err)
		}
		return nil, fmt.Errorf("cannot render the PDF: %w", err)
	}
	defer instance.FPDF_CloseDocument(&requests.FPDF_CloseDocument{Document: doc.Document})
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		return nil, fmt.Errorf("image directory: %w", err)
	}
	for _, n := range pages {
		img, err := renderDatasheetPage(instance, requests.Page{ByIndex: &requests.PageByIndex{Document: doc.Document, Index: n - 1}}, n, dpi, filepath.Join(outDir, name))
		if err != nil {
			return nil, fmt.Errorf("render page %d: %w", n, err)
		}
		images = append(images, img)
	}
	return images, nil
}

func renderDatasheetPage(instance pdfium.Pdfium, page requests.Page, num, dpi int, prefix string) (datasheetImage, error) {
	size, err := instance.GetPageSize(&requests.GetPageSize{Page: page})
	if err != nil {
		return datasheetImage{}, err
	}
	if longest := math.Max(size.Width, size.Height); longest*float64(dpi)/72 > datasheetMaxImagePixels {
		dpi = max(1, int(datasheetMaxImagePixels*72/longest))
	}
	res, err := instance.RenderPageInDPI(&requests.RenderPageInDPI{Page: page, DPI: dpi})
	if err != nil {
		return datasheetImage{}, err
	}
	defer res.Cleanup()
	path, err := filepath.Abs(fmt.Sprintf("%s-p%d-%ddpi.png", prefix, num, dpi))
	if err != nil {
		return datasheetImage{}, err
	}
	// Written beside the target and renamed, so a reader never sees half a picture.
	tmp, err := os.CreateTemp(filepath.Dir(path), ".datasheet-*.png")
	if err != nil {
		return datasheetImage{}, err
	}
	defer os.Remove(tmp.Name())
	if err := png.Encode(tmp, res.Result.Image); err != nil {
		tmp.Close()
		return datasheetImage{}, err
	}
	if err := tmp.Close(); err != nil {
		return datasheetImage{}, err
	}
	if err := os.Rename(tmp.Name(), path); err != nil {
		return datasheetImage{}, err
	}
	b := res.Result.Image.Bounds()
	return datasheetImage{Page: num, Path: path, Width: b.Dx(), Height: b.Dy(), DPI: dpi}, nil
}
