package extract

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"image/jpeg"
	"image/png"
	"io"
	"os"
	"time"

	"projectmanager/internal/ocr"
)

func extractImage(ctx context.Context, f *os.File, size int64, path, ext string, engine *ocr.Engine) (Result, error) {
	count, err := imagePages(f, size, ext)
	if err != nil {
		return Result{}, err
	}
	out := Result{Pages: count, NeedsOCR: true}
	if !engine.Available() {
		return out, nil
	}
	ocrCtx, cancel := context.WithTimeout(ctx, 3*time.Minute)
	defer cancel()
	pages, err := engine.Recognize(ocrCtx, path, nil)
	if errors.Is(err, ocr.ErrUnavailable) {
		out.Error = err.Error()
		return out, nil
	}
	if err != nil {
		return Result{}, err
	}
	if len(pages) != count {
		return Result{}, errors.New("OCR returned an unexpected image page count")
	}
	out.NeedsOCR = false
	out.OCRPages = len(pages)
	for _, page := range pages {
		out.Parts = append(out.Parts, Part{Locator: fmt.Sprintf("p. %d", page.Number), Text: page.Text})
	}
	return out, nil
}

func imagePages(f io.ReaderAt, size int64, ext string) (int, error) {
	r := io.NewSectionReader(f, 0, size)
	switch ext {
	case ".png":
		cfg, err := png.DecodeConfig(r)
		if err != nil {
			return 0, err
		}
		if err := imageDimensions(uint64(cfg.Width), uint64(cfg.Height)); err != nil {
			return 0, err
		}
		var tail [12]byte
		if _, err := f.ReadAt(tail[:], size-12); err != nil || string(tail[:]) != "\x00\x00\x00\x00IEND\xaeB\x60\x82" {
			return 0, errors.New("PNG is missing its end marker")
		}
	case ".jpg", ".jpeg":
		cfg, err := jpeg.DecodeConfig(r)
		if err != nil {
			return 0, err
		}
		if err := imageDimensions(uint64(cfg.Width), uint64(cfg.Height)); err != nil {
			return 0, err
		}
		// Some cameras append metadata or zero padding after EOI.
		tail := make([]byte, min(size, 65536))
		if _, err := f.ReadAt(tail, size-int64(len(tail))); err != nil {
			return 0, err
		}
		found := false
		for i := 1; i < len(tail); i++ {
			found = found || tail[i-1] == 0xff && tail[i] == 0xd9
		}
		if !found {
			return 0, errors.New("JPEG is missing its end marker")
		}
	default:
		return tiffPages(f, size)
	}
	return 1, nil
}

func imageDimensions(w, h uint64) error {
	if w == 0 || h == 0 || w > 40_000_000 || h > 40_000_000/w {
		return errors.New("image dimensions exceed 40 megapixels")
	}
	return nil
}

func tiffPages(f io.ReaderAt, size int64) (int, error) {
	var header [8]byte
	if _, err := f.ReadAt(header[:], 0); err != nil {
		return 0, err
	}
	var order binary.ByteOrder
	switch string(header[:2]) {
	case "II":
		order = binary.LittleEndian
	case "MM":
		order = binary.BigEndian
	default:
		return 0, errors.New("invalid TIFF byte order")
	}
	if order.Uint16(header[2:]) != 42 {
		return 0, errors.New("invalid TIFF header")
	}
	offset := int64(order.Uint32(header[4:]))
	if offset == 0 {
		return 0, errors.New("TIFF has no frames")
	}
	seen := map[int64]bool{}
	for offset != 0 {
		if offset < 8 || offset > size-6 || seen[offset] || len(seen) >= maxPages {
			return 0, errors.New("invalid TIFF frame table")
		}
		seen[offset] = true
		var number [2]byte
		if _, err := f.ReadAt(number[:], offset); err != nil {
			return 0, err
		}
		count := int(order.Uint16(number[:]))
		if count > 4096 || offset+2+int64(count)*12+4 > size {
			return 0, errors.New("invalid TIFF entries")
		}
		table := make([]byte, count*12+4)
		if _, err := f.ReadAt(table, offset+2); err != nil {
			return 0, err
		}
		var w, h uint64
		for i := 0; i < count; i++ {
			entry := table[i*12:]
			tag := order.Uint16(entry)
			if (tag != 256 && tag != 257) || order.Uint32(entry[4:]) != 1 {
				continue
			}
			var value uint64
			switch order.Uint16(entry[2:]) {
			case 3:
				value = uint64(order.Uint16(entry[8:]))
			case 4:
				value = uint64(order.Uint32(entry[8:]))
			}
			if tag == 256 {
				w = value
			} else {
				h = value
			}
		}
		if err := imageDimensions(w, h); err != nil {
			return 0, err
		}
		offset = int64(order.Uint32(table[count*12:]))
	}
	return len(seen), nil
}
