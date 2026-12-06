package media

import (
	"bytes"
	"encoding/binary"
	"errors"
	"hash/crc32"
	"image"
	"image/png"
	"testing"
)

// A tiny PNG whose IHDR declares 40000x40000 pixels must be refused before
// decoding, not allocate gigabytes.
func TestGenerateThumbnailsRejectsDecompressionBomb(t *testing.T) {
	var buf bytes.Buffer
	if err := png.Encode(&buf, image.NewRGBA(image.Rect(0, 0, 1, 1))); err != nil {
		t.Fatal(err)
	}
	b := buf.Bytes()
	// IHDR data starts after the 8-byte signature, 4-byte length and 4-byte type.
	binary.BigEndian.PutUint32(b[16:20], 40000)
	binary.BigEndian.PutUint32(b[20:24], 40000)
	binary.BigEndian.PutUint32(b[29:33], crc32.ChecksumIEEE(b[12:29]))

	if _, err := GenerateThumbnails(bytes.NewReader(b)); !errors.Is(err, ErrImageTooLarge) {
		t.Fatalf("want ErrImageTooLarge, got %v", err)
	}
}

func TestGenerateThumbnailsStillWorks(t *testing.T) {
	var buf bytes.Buffer
	if err := png.Encode(&buf, image.NewRGBA(image.Rect(0, 0, 800, 600))); err != nil {
		t.Fatal(err)
	}
	th, err := GenerateThumbnails(&buf)
	if err != nil || len(th.Thumb) == 0 || len(th.Micro) == 0 {
		t.Fatalf("normal image: %v", err)
	}
}
