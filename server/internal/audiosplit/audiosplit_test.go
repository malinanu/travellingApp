package audiosplit

import (
	"bytes"
	"encoding/binary"
	"errors"
	"math"
	"testing"
)

// mp3Frame is one MPEG-1 layer III frame at 128 kbps, 44.1 kHz (417 bytes
// without padding), filled with fill.
func mp3Frame(fill byte) []byte {
	f := make([]byte, 417)
	copy(f, []byte{0xff, 0xfb, 0x90, 0x00})
	for i := 4; i < len(f); i++ {
		f[i] = fill
	}
	return f
}

// adtsFrame is one AAC-LC ADTS frame at 44.1 kHz (no CRC) of n bytes.
func adtsFrame(n int) []byte {
	f := make([]byte, n)
	f[0], f[1] = 0xff, 0xf1
	f[2] = 1<<6 | 4<<2 // AAC LC, 44.1 kHz
	f[3] = byte(n>>11) & 3
	f[4] = byte(n >> 3)
	f[5] = byte(n<<5) | 0x1f
	f[6] = 0xfc
	return f
}

func id3Tag(body int) []byte {
	t := []byte{'I', 'D', '3', 4, 0, 0, 0, 0, 0, 0}
	t[6], t[7], t[8], t[9] = byte(body>>21)&0x7f, byte(body>>14)&0x7f, byte(body>>7)&0x7f, byte(body)&0x7f
	// The tag's body holds a fake frame sync, which must be skipped with it.
	b := make([]byte, body)
	copy(b, []byte{0xff, 0xfb, 0x90, 0x00})
	return append(t, b...)
}

func collect(t *testing.T, data []byte, format Format, maxSec float64, maxBytes int) ([]Piece, float64) {
	t.Helper()
	var pieces []Piece
	total, err := Split(bytes.NewReader(data), format, maxSec, maxBytes, func(p Piece) error {
		pieces = append(pieces, p)
		return nil
	})
	if err != nil {
		t.Fatalf("split: %v", err)
	}
	return pieces, total
}

func TestSplitMP3(t *testing.T) {
	const frames = 2000 // 2000 * 1152 / 44100 = 52.24 s
	var buf bytes.Buffer
	buf.Write(id3Tag(300))
	for i := 0; i < frames; i++ {
		buf.Write(mp3Frame(byte(i)))
		if i == 1000 {
			buf.WriteString("junk between frames")
		}
	}
	buf.WriteString("TAG") // a cut-off ID3v1 trailer
	data := buf.Bytes()

	if f, err := Sniff(data[:4096]); err != nil || f != FormatMP3 {
		t.Fatalf("sniff = %v %v", f, err)
	}
	pieces, total := collect(t, data, FormatMP3, 20, 1<<30)
	want := frames * 1152.0 / 44100
	if math.Abs(total-want) > 1e-6 {
		t.Fatalf("total = %v, want %v", total, want)
	}
	if len(pieces) != 3 {
		t.Fatalf("%d pieces, want 3", len(pieces))
	}
	var sum float64
	n := 0
	for i, p := range pieces {
		if math.Abs(p.Start-sum) > 1e-9 || p.Duration > 20 {
			t.Errorf("piece %d: start %v (want %v) duration %v", i, p.Start, sum, p.Duration)
		}
		if len(p.Data)%417 != 0 || p.Data[0] != 0xff {
			t.Errorf("piece %d isn't whole frames (%d bytes)", i, len(p.Data))
		}
		sum += p.Duration
		n += len(p.Data) / 417
	}
	if n != frames {
		t.Errorf("%d frames kept, want %d", n, frames)
	}

	// The byte cap splits too.
	pieces, _ = collect(t, data, FormatMP3, 3600, 417*500)
	if len(pieces) != 4 || len(pieces[0].Data) != 417*500 {
		t.Errorf("byte cap: %d pieces, first %d bytes", len(pieces), len(pieces[0].Data))
	}
}

func TestSplitADTS(t *testing.T) {
	var buf bytes.Buffer
	for i := 0; i < 431; i++ { // 431 * 1024 / 44100 = 10.0 s
		buf.Write(adtsFrame(200 + i%50))
	}
	data := buf.Bytes()
	if f, err := Sniff(data); err != nil || f != FormatADTS {
		t.Fatalf("sniff = %v %v", f, err)
	}
	pieces, total := collect(t, data, FormatADTS, 4, 1<<30)
	if math.Abs(total-431*1024.0/44100) > 1e-6 || len(pieces) != 3 {
		t.Fatalf("total %v, %d pieces", total, len(pieces))
	}
}

func TestSplitRejectsNonAudio(t *testing.T) {
	junk := bytes.Repeat([]byte("not audio at all "), 1000)
	if _, err := Sniff(junk); !errors.Is(err, ErrUnrecognised) {
		t.Errorf("sniff junk: %v", err)
	}
	_, err := Split(bytes.NewReader(junk), FormatMP3, 600, 1<<20, func(Piece) error { return nil })
	if !errors.Is(err, ErrNoAudio) {
		t.Errorf("split junk: %v", err)
	}
}

func box(typ string, body []byte) []byte {
	b := make([]byte, 8, 8+len(body))
	binary.BigEndian.PutUint32(b, uint32(8+len(body)))
	copy(b[4:], typ)
	return append(b, body...)
}

func TestMP4Duration(t *testing.T) {
	mvhd := make([]byte, 100)
	binary.BigEndian.PutUint32(mvhd[12:], 1000)    // timescale
	binary.BigEndian.PutUint32(mvhd[16:], 5400500) // 5400.5 s
	file := append(box("ftyp", []byte("M4A isomiso2")), box("mdat", make([]byte, 5000))...)
	file = append(file, box("moov", append(box("trak", make([]byte, 40)), box("mvhd", mvhd)...))...)

	if f, err := Sniff(file); err != nil || f != FormatMP4 {
		t.Fatalf("sniff = %v %v", f, err)
	}
	d, err := MP4Duration(bytes.NewReader(file), int64(len(file)))
	if err != nil || d != 5400.5 {
		t.Fatalf("duration = %v %v", d, err)
	}
	if _, err := MP4Duration(bytes.NewReader(file[:200]), 200); err == nil {
		t.Error("a file cut before moov read fine")
	}
}
