// Package audiosplit cuts an uploaded audio guide into short pieces that
// can each be sent to Gemini inline, without ffmpeg.
//
// MP3 and ADTS AAC are plain sequences of self-contained frames, so a
// piece is just a run of whole frames: it plays on its own and its length
// is the sum of its frames' sample counts, which makes every piece's start
// time exact. M4A (an MP4 container) can't be cut that way; for it the
// package only reads the length from the container's header, and the
// caller sends the whole file and asks for one time window at a time.
package audiosplit

import (
	"bufio"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
)

// Format is how a recording is stored.
type Format string

const (
	FormatMP3  Format = "mp3"
	FormatADTS Format = "aac"
	FormatMP4  Format = "m4a"
)

// MimeType is the type Gemini is told for a piece in this format.
func (f Format) MimeType() string {
	switch f {
	case FormatMP3:
		return "audio/mp3"
	case FormatADTS:
		return "audio/aac"
	case FormatMP4:
		return "audio/mp4"
	}
	return "application/octet-stream"
}

// ErrUnrecognised means the bytes aren't MP3, ADTS AAC or MP4 audio.
var ErrUnrecognised = errors.New("audiosplit: not an MP3, AAC or M4A recording")

// ErrNoAudio means the file has a recognised start but no playable frames.
var ErrNoAudio = errors.New("audiosplit: no audio frames found")

// Sniff tells the format from the first bytes of a file (a few hundred are
// plenty, plus any leading ID3 tag). It ignores the upload's content type,
// which the client chose.
func Sniff(head []byte) (Format, error) {
	if len(head) >= 12 && string(head[4:8]) == "ftyp" {
		return FormatMP4, nil
	}
	b := head
	if n := id3Size(b); n > 0 {
		if n >= len(b) {
			return "", ErrUnrecognised
		}
		b = b[n:]
	}
	for i := 0; i+8 <= len(b) && i < 4096; i++ {
		if _, ok := parseADTS(b[i:]); ok {
			return FormatADTS, nil
		}
		if _, ok := parseMP3(b[i:]); ok {
			return FormatMP3, nil
		}
	}
	return "", ErrUnrecognised
}

// id3Size is the length of an ID3v2 tag at the start of b, or 0.
func id3Size(b []byte) int {
	if len(b) < 10 || string(b[:3]) != "ID3" {
		return 0
	}
	n := int(b[6]&0x7f)<<21 | int(b[7]&0x7f)<<14 | int(b[8]&0x7f)<<7 | int(b[9]&0x7f)
	n += 10
	if b[5]&0x10 != 0 { // footer present
		n += 10
	}
	return n
}

// frame is one parsed frame header.
type frame struct {
	length     int     // bytes, header included
	seconds    float64 // playing time
	sampleRate int
}

var (
	// Kbps by [version-1 ? 0 : 1][layer-1][index]; MPEG-2 and 2.5 share a table.
	mp3Bitrates = [2][3][16]int{
		{ // MPEG-1
			{0, 32, 64, 96, 128, 160, 192, 224, 256, 288, 320, 352, 384, 416, 448, 0}, // layer I
			{0, 32, 48, 56, 64, 80, 96, 112, 128, 160, 192, 224, 256, 320, 384, 0},    // layer II
			{0, 32, 40, 48, 56, 64, 80, 96, 112, 128, 160, 192, 224, 256, 320, 0},     // layer III
		},
		{ // MPEG-2 / 2.5
			{0, 32, 48, 56, 64, 80, 96, 112, 128, 144, 160, 176, 192, 224, 256, 0},
			{0, 8, 16, 24, 32, 40, 48, 56, 64, 80, 96, 112, 128, 144, 160, 0},
			{0, 8, 16, 24, 32, 40, 48, 56, 64, 80, 96, 112, 128, 144, 160, 0},
		},
	}
	mp3SampleRates = map[int][3]int{
		1:  {44100, 48000, 32000}, // MPEG-1
		2:  {22050, 24000, 16000}, // MPEG-2
		25: {11025, 12000, 8000},  // MPEG-2.5
	}
	adtsSampleRates = [16]int{96000, 88200, 64000, 48000, 44100, 32000, 24000, 22050, 16000, 12000, 11025, 8000, 7350, 0, 0, 0}
)

// parseMP3 reads an MPEG audio frame header at the start of b.
func parseMP3(b []byte) (frame, bool) {
	if len(b) < 4 || b[0] != 0xff || b[1]&0xe0 != 0xe0 {
		return frame{}, false
	}
	var version int
	switch (b[1] >> 3) & 3 {
	case 0:
		version = 25
	case 2:
		version = 2
	case 3:
		version = 1
	default:
		return frame{}, false
	}
	layer := 4 - int((b[1]>>1)&3) // 1, 2 or 3; 4 is reserved
	if layer == 4 {
		return frame{}, false
	}
	brIdx, srIdx := int(b[2]>>4), int((b[2]>>2)&3)
	if brIdx == 0 || brIdx == 15 || srIdx == 3 {
		return frame{}, false // free-format or invalid
	}
	table := 0
	if version != 1 {
		table = 1
	}
	bitrate := mp3Bitrates[table][layer-1][brIdx] * 1000
	sr := mp3SampleRates[version][srIdx]
	pad := int((b[2] >> 1) & 1)
	var length, samples int
	switch {
	case layer == 1:
		length, samples = (12*bitrate/sr+pad)*4, 384
	case layer == 2 || version == 1:
		length, samples = 144*bitrate/sr+pad, 1152
	default: // layer III, MPEG-2/2.5
		length, samples = 72*bitrate/sr+pad, 576
	}
	if length < 4 {
		return frame{}, false
	}
	return frame{length: length, seconds: float64(samples) / float64(sr), sampleRate: sr}, true
}

// parseADTS reads an ADTS AAC frame header at the start of b.
func parseADTS(b []byte) (frame, bool) {
	if len(b) < 7 || b[0] != 0xff || b[1]&0xf6 != 0xf0 {
		return frame{}, false
	}
	sr := adtsSampleRates[(b[2]>>2)&0x0f]
	if sr == 0 {
		return frame{}, false
	}
	length := int(b[3]&3)<<11 | int(b[4])<<3 | int(b[5]>>5)
	header := 7
	if b[1]&1 == 0 { // CRC present
		header = 9
	}
	if length < header {
		return frame{}, false
	}
	blocks := int(b[6]&3) + 1
	return frame{length: length, seconds: float64(1024*blocks) / float64(sr), sampleRate: sr}, true
}

// Piece is one run of whole frames.
type Piece struct {
	Start    float64 // seconds from the start of the recording
	Duration float64
	Data     []byte
}

// Split reads an MP3 or ADTS AAC recording and calls fn with pieces of at
// most maxSeconds and maxBytes (a single frame may exceed maxBytes only if
// it is bigger on its own), in order. It returns the recording's length.
// Bytes between frames (tags, junk) are skipped; a false frame sync inside
// junk is ruled out by checking that the next frame follows.
func Split(r io.Reader, format Format, maxSeconds float64, maxBytes int, fn func(Piece) error) (float64, error) {
	var parse func([]byte) (frame, bool)
	switch format {
	case FormatMP3:
		parse = parseMP3
	case FormatADTS:
		parse = parseADTS
	default:
		return 0, fmt.Errorf("audiosplit: can't split %s", format)
	}
	br := bufio.NewReaderSize(r, 1<<20)

	// Skip a leading ID3v2 tag.
	if head, _ := br.Peek(10); id3Size(head) > 0 {
		if _, err := br.Discard(id3Size(head)); err != nil {
			return 0, ErrNoAudio
		}
	}

	var (
		total    float64
		cur      Piece
		frames   int
		lastRate int
		resynced bool
	)
	flush := func() error {
		if len(cur.Data) == 0 {
			return nil
		}
		err := fn(cur)
		cur = Piece{Start: total}
		return err
	}
	for {
		head, _ := br.Peek(10)
		if len(head) < 4 {
			break
		}
		f, ok := parse(head)
		if ok && (frames == 0 || resynced || f.sampleRate != lastRate) {
			// At the first frame, after skipped bytes or on a change of
			// stream settings, make sure the next frame lines up too, so a
			// sync pattern inside a tag or junk isn't taken for audio.
			next, _ := br.Peek(f.length + 10)
			switch {
			case len(next) >= f.length+4:
				_, ok = parse(next[f.length:])
			case len(next) < f.length:
				ok = false // can't be a whole frame
			}
		}
		if !ok {
			if _, err := br.Discard(1); err != nil {
				break
			}
			resynced = true
			continue
		}
		data := make([]byte, f.length)
		if n, _ := io.ReadFull(br, data); n < f.length {
			break // a cut-off last frame
		}
		if len(cur.Data) > 0 && (cur.Duration+f.seconds > maxSeconds || len(cur.Data)+f.length > maxBytes) {
			if err := flush(); err != nil {
				return total, err
			}
		}
		cur.Data = append(cur.Data, data...)
		cur.Duration += f.seconds
		total += f.seconds
		frames++
		lastRate = f.sampleRate
		resynced = false
	}
	if frames == 0 {
		return 0, ErrNoAudio
	}
	return total, flush()
}

// MP4Duration reads an MP4/M4A file's length from its movie header (moov >
// mvhd), wherever moov sits in the file.
func MP4Duration(r io.ReaderAt, size int64) (float64, error) {
	moov, moovSize, err := findBox(r, 0, size, "moov")
	if err != nil {
		return 0, err
	}
	mvhd, mvhdSize, err := findBox(r, moov, moov+moovSize, "mvhd")
	if err != nil {
		return 0, err
	}
	if mvhdSize < 4 {
		return 0, errors.New("audiosplit: short mvhd box")
	}
	head := make([]byte, 32)
	n, _ := r.ReadAt(head, mvhd)
	head = head[:n]
	var timescale, duration uint64
	switch {
	case len(head) >= 20 && head[0] == 0:
		timescale = uint64(binary.BigEndian.Uint32(head[12:16]))
		duration = uint64(binary.BigEndian.Uint32(head[16:20]))
	case len(head) >= 32 && head[0] == 1:
		timescale = uint64(binary.BigEndian.Uint32(head[20:24]))
		duration = binary.BigEndian.Uint64(head[24:32])
	default:
		return 0, errors.New("audiosplit: unreadable mvhd box")
	}
	if timescale == 0 || duration == 0 || duration == 0xffffffff || duration == 1<<64-1 {
		return 0, errors.New("audiosplit: the M4A file doesn't say how long it is")
	}
	return float64(duration) / float64(timescale), nil
}

// findBox finds a box of the given type among the boxes in [from, to) and
// returns where its body starts and how long the body is.
func findBox(r io.ReaderAt, from, to int64, typ string) (int64, int64, error) {
	hdr := make([]byte, 16)
	for pos := from; pos+8 <= to; {
		if n, _ := r.ReadAt(hdr, pos); n < 8 {
			break
		}
		size := int64(binary.BigEndian.Uint32(hdr[:4]))
		head := int64(8)
		switch size {
		case 0:
			size = to - pos
		case 1:
			size = int64(binary.BigEndian.Uint64(hdr[8:16]))
			head = 16
		}
		if size < head || pos+size > to {
			return 0, 0, fmt.Errorf("audiosplit: damaged MP4 box at %d", pos)
		}
		if string(hdr[4:8]) == typ {
			return pos + head, size - head, nil
		}
		pos += size
	}
	return 0, 0, fmt.Errorf("audiosplit: no %s box in the M4A file", typ)
}
