package subtitles

import (
	"bytes"
	"context"
	"encoding/binary"
	"reflect"
	"testing"
)

// ebml encodes an element with an 8-byte size (valid EBML, simple to lay out).
func ebml(id uint32, data ...[]byte) []byte {
	var b bytes.Buffer
	idb := binary.BigEndian.AppendUint32(nil, id)
	for len(idb) > 1 && idb[0] == 0 {
		idb = idb[1:]
	}
	b.Write(idb)
	body := bytes.Join(data, nil)
	b.Write(append([]byte{0x01}, binary.BigEndian.AppendUint64(nil, uint64(len(body)))[1:]...))
	b.Write(body)
	return b.Bytes()
}

func ebmlUint(id uint32, v uint64) []byte { return ebml(id, binary.BigEndian.AppendUint64(nil, v)) }

// pgsMKV builds a Matroska file with one PGS track (position 0) whose display
// sets show (objects > 0) or clear at the given times (ms), Cues before the
// Cluster; withRel false leaves CueRelativePosition out (whole-cluster reads).
func pgsMKV(events []pgsEvent, withRel bool) []byte {
	sets := make([]pgsSet, len(events))
	for i, e := range events {
		pcs := []byte{0x16, 0, 11, 0, 16, 0, 16, 0x10, 0, 1, 0x80, 0, 0, 0}
		if e.show {
			pcs[13] = 1
		}
		sets[i] = pgsSet{e.at, pcs}
	}
	return pgsSetsMKV(sets, withRel)
}

// pgsSetsMKV builds a Matroska file with one PGS track holding these display sets.
func pgsSetsMKV(sets []pgsSet, withRel bool) []byte {
	var blocks [][]byte
	for _, e := range sets {
		blocks = append(blocks, ebml(idSimpleBlock, []byte{0x81, byte(e.at >> 8), byte(e.at), 0x80}, e.payload))
	}
	cluster := ebml(idCluster, append([][]byte{ebmlUint(idTimestamp, 0)}, blocks...)...)
	tracks := ebml(idTracks, ebml(idTrackEntry, ebmlUint(idTrackNumber, 1), ebmlUint(idTrackType, 17), ebml(idCodecID, []byte(pgsCodec))))
	cues := func(clusterPos uint64) []byte {
		var points [][]byte
		rel := uint64(len(ebmlUint(idTimestamp, 0)))
		for i, e := range sets {
			pos := [][]byte{ebmlUint(idCueTrack, 1), ebmlUint(idCueCluster, clusterPos)}
			if withRel {
				pos = append(pos, ebmlUint(idCueRelative, rel))
			}
			points = append(points, ebml(idCuePoint, ebmlUint(idCueTime, uint64(e.at)), ebml(idCuePositions, pos...)))
			rel += uint64(len(blocks[i]))
		}
		return ebml(idCues, points...)
	}
	pos := uint64(len(tracks) + len(cues(0)))
	return append(ebml(idEBML), ebml(idSegment, tracks, cues(pos), cluster)...)
}

func TestReadPGS(t *testing.T) {
	t.Parallel()
	events := []pgsEvent{{1000, true}, {2500, false}, {4000, true}, {6000, true}, {7000, false}, {9000, true}}
	want := []Cue{{1000, 2500, ImageText}, {4000, 6000, ImageText}, {6000, 7000, ImageText}, {9000, 9000 + maxImageCue, ImageText}}
	ctx := context.Background()
	unindexed := bytes.ReplaceAll(pgsMKV(events, true), []byte{0x1C, 0x53, 0xBB, 0x6B}, []byte{0x1C, 0x53, 0xBB, 0x6C})
	tests := []struct {
		name string
		read func() ([]Cue, error)
	}{
		{"indexed blocks", func() ([]Cue, error) { return ReadMKV(ctx, bytes.NewReader(pgsMKV(events, true)), 0) }},
		{"indexed clusters", func() ([]Cue, error) { return ReadMKV(ctx, bytes.NewReader(pgsMKV(events, false)), 0) }},
		{"full scan", func() ([]Cue, error) {
			m, err := ScanMKV(ctx, bytes.NewReader(unindexed), nil)
			return m[0], err
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := tt.read()
			if err != nil || !reflect.DeepEqual(got, want) {
				t.Fatalf("got %+v, %v; want %+v", got, err, want)
			}
			if !TimingOnly(got) {
				t.Fatal("TimingOnly = false")
			}
		})
	}
}
