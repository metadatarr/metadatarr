// Package hls reads the audio of an HLS stream Plex's transcoder makes
// (#239): a media playlist's segments and the audio elementary stream inside
// their MPEG-TS packets. It decodes nothing: the MP3 or AAC (ADTS) frames are
// kept as they are, to be sent to a speech-to-text model.
package hls

import (
	"bufio"
	"bytes"
	"errors"
	"strconv"
	"strings"
)

const tsPacket = 188

// Audio stream types of a PMT: MPEG-1/2 audio (MP3) and AAC in ADTS.
const (
	typeMPEG1 = 0x03
	typeMPEG2 = 0x04
	typeADTS  = 0x0F
)

// Format is the audio's container name, as OpenRouter takes it: "mp3" or "aac".
type Format string

// Audio is the audio elementary stream of an MPEG-TS segment.
type Audio struct {
	Format Format
	Data   []byte
}

// ErrNoAudio is a segment with no MP3 or AAC stream.
var ErrNoAudio = errors.New("no audio stream in the segment")

// DemuxAudio returns the first MP3 or AAC stream of an MPEG-TS segment. A
// segment that holds no packet (Plex's 188-byte stubs before an offset)
// answers an empty Audio and no error.
func DemuxAudio(ts []byte) (Audio, error) {
	var pmtPID, audioPID = -1, -1
	var format Format
	var out bytes.Buffer
	var pes []byte // the PES packet being collected
	flush := func() {
		if len(pes) >= 9 && pes[0] == 0 && pes[1] == 0 && pes[2] == 1 {
			hdr := 9 + int(pes[8])
			if hdr <= len(pes) {
				out.Write(pes[hdr:])
			}
		}
		pes = pes[:0]
	}
	// Resync on 0x47 in case a segment starts mid-packet.
	start := bytes.IndexByte(ts, 0x47)
	if start < 0 {
		return Audio{}, nil
	}
	for off := start; off+tsPacket <= len(ts); off += tsPacket {
		p := ts[off : off+tsPacket]
		if p[0] != 0x47 {
			return Audio{}, errors.New("lost MPEG-TS sync")
		}
		pusi := p[1]&0x40 != 0
		pid := int(p[1]&0x1F)<<8 | int(p[2])
		afc := p[3] >> 4 & 3
		payload := p[4:]
		if afc&2 != 0 { // adaptation field
			n := int(payload[0])
			if 1+n > len(payload) {
				continue
			}
			payload = payload[1+n:]
		}
		if afc&1 == 0 || len(payload) == 0 {
			continue
		}
		switch {
		case pid == 0 && pmtPID < 0 && pusi:
			pmtPID = patProgram(payload)
		case pid == pmtPID && audioPID < 0 && pusi:
			audioPID, format = pmtAudio(payload)
		case pid == audioPID:
			if pusi {
				flush()
			}
			pes = append(pes, payload...)
		}
	}
	flush()
	if out.Len() == 0 {
		if audioPID < 0 && pmtPID >= 0 {
			return Audio{}, ErrNoAudio
		}
		return Audio{}, nil
	}
	return Audio{Format: format, Data: out.Bytes()}, nil
}

// patProgram returns the PID of the first program's PMT (-1 if none).
func patProgram(payload []byte) int {
	if len(payload) < 1 {
		return -1
	}
	s := payload[1+int(payload[0]):] // pointer field
	if len(s) < 12 || s[0] != 0 {
		return -1
	}
	end := 3 + (int(s[1]&0x0F)<<8 | int(s[2])) - 4 // before the CRC
	for i := 8; i+4 <= end && i+4 <= len(s); i += 4 {
		if prog := int(s[i])<<8 | int(s[i+1]); prog != 0 {
			return int(s[i+2]&0x1F)<<8 | int(s[i+3])
		}
	}
	return -1
}

// pmtAudio returns the PID and format of the first MP3 or AAC stream of a PMT.
func pmtAudio(payload []byte) (int, Format) {
	if len(payload) < 1 {
		return -1, ""
	}
	s := payload[1+int(payload[0]):]
	if len(s) < 12 || s[0] != 2 {
		return -1, ""
	}
	end := min(len(s), 3+(int(s[1]&0x0F)<<8|int(s[2]))-4)
	i := 12 + (int(s[10]&0x0F)<<8 | int(s[11])) // after the program info
	for i+5 <= end {
		typ, pid := s[i], int(s[i+1]&0x1F)<<8|int(s[i+2])
		switch typ {
		case typeMPEG1, typeMPEG2:
			return pid, "mp3"
		case typeADTS:
			return pid, "aac"
		}
		i += 5 + (int(s[i+3]&0x0F)<<8 | int(s[i+4]))
	}
	return -1, ""
}

// Playlist is what an HLS playlist lists.
type Playlist struct {
	// Variants are a master playlist's streams, as written.
	Variants []string
	// Segments are a media playlist's segments, as written, with their
	// durations in seconds.
	Segments []Segment
	// Target is EXT-X-TARGETDURATION in seconds.
	Target float64
}

// Segment is a media playlist entry.
type Segment struct {
	URI      string
	Duration float64
}

// ParsePlaylist reads a master or media playlist.
func ParsePlaylist(data []byte) Playlist {
	var pl Playlist
	sc := bufio.NewScanner(bytes.NewReader(data))
	sc.Buffer(make([]byte, 64<<10), 4<<20)
	dur, stream := 0.0, false
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		switch {
		case line == "":
		case strings.HasPrefix(line, "#EXT-X-TARGETDURATION:"):
			pl.Target, _ = strconv.ParseFloat(strings.TrimPrefix(line, "#EXT-X-TARGETDURATION:"), 64)
		case strings.HasPrefix(line, "#EXT-X-STREAM-INF"):
			stream = true
		case strings.HasPrefix(line, "#EXTINF:"):
			v, _, _ := strings.Cut(strings.TrimPrefix(line, "#EXTINF:"), ",")
			dur, _ = strconv.ParseFloat(v, 64)
		case strings.HasPrefix(line, "#"):
		case stream:
			pl.Variants, stream = append(pl.Variants, line), false
		default:
			pl.Segments = append(pl.Segments, Segment{URI: line, Duration: dur})
			dur = 0
		}
	}
	return pl
}
