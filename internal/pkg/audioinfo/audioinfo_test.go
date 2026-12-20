package audioinfo

import (
	"bytes"
	"encoding/binary"
	"math"
	"testing"
)

func almostEqual(a, b, tol float64) bool {
	return math.Abs(a-b) <= tol
}

func makeID3Header(size int, footer bool) []byte {
	hdr := make([]byte, 10)
	copy(hdr[0:3], "ID3")
	hdr[3] = 4 // v2.4
	if footer {
		hdr[5] = 0x10
	}
	hdr[6] = byte((size >> 21) & 0x7F)
	hdr[7] = byte((size >> 14) & 0x7F)
	hdr[8] = byte((size >> 7) & 0x7F)
	hdr[9] = byte(size & 0x7F)
	return hdr
}

func buildMP3Xing(versionBits, layerBits, bitrateIdx, sampleRateIdx, channelMode int, tag string, frames, vbrBytes uint32, id3Size int, footer bool, junkBeforeSync int) []byte {
	var buf bytes.Buffer
	if id3Size > 0 {
		buf.Write(makeID3Header(id3Size, footer))
		buf.Write(make([]byte, id3Size))
		if footer {
			footerBuf := make([]byte, 10)
			copy(footerBuf[0:3], "3DI")
			buf.Write(footerBuf)
		}
	}
	if junkBeforeSync > 0 {
		buf.Write(make([]byte, junkBeforeSync))
	}

	h := uint32(0xFFE00000) |
		uint32(versionBits&0x3)<<19 |
		uint32(layerBits&0x3)<<17 |
		1<<16 | // no CRC
		uint32(bitrateIdx&0xF)<<12 |
		uint32(sampleRateIdx&0x3)<<10 |
		uint32(channelMode&0x3)<<6
	hdr := make([]byte, 4)
	binary.BigEndian.PutUint32(hdr, h)
	buf.Write(hdr)

	sideInfo := mpegSideInfoLength(versionBits, channelMode)
	buf.Write(make([]byte, sideInfo))

	if tag != "" {
		buf.WriteString(tag)
		flags := uint32(0x01)
		if vbrBytes > 0 {
			flags |= 0x02
		}
		var tmp [4]byte
		binary.BigEndian.PutUint32(tmp[:], flags)
		buf.Write(tmp[:])
		binary.BigEndian.PutUint32(tmp[:], frames)
		buf.Write(tmp[:])
		if vbrBytes > 0 {
			binary.BigEndian.PutUint32(tmp[:], vbrBytes)
			buf.Write(tmp[:])
		}
	}
	buf.Write(make([]byte, 512))
	return buf.Bytes()
}

func TestExtract_MP3_ID3SynchsafeFooterAndXing(t *testing.T) {
	// MPEG1 (3), Layer III (1), 128kbps (9), 44100Hz (0), stereo (0 -> 32-byte side info)
	data := buildMP3Xing(3, 1, 9, 0, 0, "Xing", 1000, 500000, 300, true, 64)

	info, err := Extract(bytes.NewReader(data))
	if err != nil {
		t.Fatalf("Extract failed: %v", err)
	}
	wantDur := float64(1000*1152) / 44100.0
	if info.Format != "mp3" {
		t.Errorf("Format = %q, want mp3", info.Format)
	}
	if !almostEqual(info.Duration, wantDur, 0.001) {
		t.Errorf("Duration = %v, want %v", info.Duration, wantDur)
	}
	if info.SampleRate != 44100 {
		t.Errorf("SampleRate = %d, want 44100", info.SampleRate)
	}
	wantBitrate := int(float64(500000) * 8 / wantDur / 1000)
	if info.Bitrate != wantBitrate {
		t.Errorf("Bitrate = %d, want %d", info.Bitrate, wantBitrate)
	}
}

func TestExtract_MP3_MPEG1MonoInfo(t *testing.T) {
	// MPEG1 (3), Layer III (1), 128kbps (9), 48000Hz (1), mono (3 -> 17-byte side info)
	data := buildMP3Xing(3, 1, 9, 1, 3, "Info", 500, 0, 0, false, 0)

	info, err := Extract(bytes.NewReader(data))
	if err != nil {
		t.Fatalf("Extract failed: %v", err)
	}
	wantDur := float64(500*1152) / 48000.0
	if !almostEqual(info.Duration, wantDur, 0.001) {
		t.Errorf("Duration = %v, want %v", info.Duration, wantDur)
	}
	if info.SampleRate != 48000 {
		t.Errorf("SampleRate = %d, want 48000", info.SampleRate)
	}
}

func TestExtract_MP3_MPEG2MonoXing(t *testing.T) {
	// MPEG2 (2), Layer III (1), 64kbps (8), 22050Hz (0), mono (3 -> 9-byte side info)
	data := buildMP3Xing(2, 1, 8, 0, 3, "Xing", 400, 0, 0, false, 0)

	info, err := Extract(bytes.NewReader(data))
	if err != nil {
		t.Fatalf("Extract failed: %v", err)
	}
	wantDur := float64(400*576) / 22050.0
	if !almostEqual(info.Duration, wantDur, 0.001) {
		t.Errorf("Duration = %v, want %v", info.Duration, wantDur)
	}
	if info.SampleRate != 22050 {
		t.Errorf("SampleRate = %d, want 22050", info.SampleRate)
	}
	if info.Bitrate != 64 {
		t.Errorf("Bitrate = %d, want 64", info.Bitrate)
	}
}

func TestExtract_MP3_CBRFallbackSubtractsID3Offset(t *testing.T) {
	const id3Size = 4000
	const audioBytes = 16000
	var buf bytes.Buffer
	buf.Write(makeID3Header(id3Size, false))
	buf.Write(make([]byte, id3Size))

	// MPEG1 Layer III, 128kbps (9), 44100Hz (0), stereo
	buf.Write([]byte{0xFF, 0xFB, 0x90, 0x00})
	buf.Write(make([]byte, audioBytes-4))

	info, err := Extract(bytes.NewReader(buf.Bytes()))
	if err != nil {
		t.Fatalf("Extract failed: %v", err)
	}
	wantDur := float64(audioBytes) * 8 / float64(128*1000)
	if !almostEqual(info.Duration, wantDur, 0.001) {
		t.Errorf("Duration = %v, want %v (ID3 offset not subtracted?)", info.Duration, wantDur)
	}
}

func TestExtract_FLAC_StreamInfo20BitSRAnd36BitSamples(t *testing.T) {
	var buf bytes.Buffer
	buf.WriteString("fLaC")
	// Block header: last block (0x80) | type STREAMINFO (0), length 34
	buf.Write([]byte{0x80, 0x00, 0x00, 0x22})

	info := make([]byte, 34)
	sampleRate := uint32(96000) // needs > 16 bits
	channels := uint32(2)
	bps := uint32(24)
	totalSamples := uint64(0x100123456) // > 2^32, uses top 4 bits in info[13]

	info[10] = byte(sampleRate >> 12)
	info[11] = byte(sampleRate >> 4)
	info[12] = byte((sampleRate&0x0F)<<4 | ((channels - 1) << 1) | ((bps - 1) >> 4))
	info[13] = byte(((bps-1)&0x0F)<<4) | byte((totalSamples>>32)&0x0F)
	info[14] = byte(totalSamples >> 24)
	info[15] = byte(totalSamples >> 16)
	info[16] = byte(totalSamples >> 8)
	info[17] = byte(totalSamples)
	buf.Write(info)
	buf.Write(make([]byte, 2048))

	got, err := Extract(bytes.NewReader(buf.Bytes()))
	if err != nil {
		t.Fatalf("Extract failed: %v", err)
	}
	wantDur := float64(totalSamples) / float64(sampleRate)
	if got.Format != "flac" {
		t.Errorf("Format = %q, want flac", got.Format)
	}
	if got.SampleRate != int(sampleRate) {
		t.Errorf("SampleRate = %d, want %d", got.SampleRate, sampleRate)
	}
	if !almostEqual(got.Duration, wantDur, 0.001) {
		t.Errorf("Duration = %v, want %v", got.Duration, wantDur)
	}
	if got.Bitrate != 0 && got.Duration == 0 {
		t.Errorf("unexpected bitrate without duration")
	}

	// Test realistic duration so integer bitrate > 0
	var buf2 bytes.Buffer
	buf2.WriteString("fLaC")
	buf2.Write([]byte{0x80, 0x00, 0x00, 0x22})
	info2 := make([]byte, 34)
	sr2 := uint32(44100)
	samples2 := uint64(44100 * 10)
	info2[10] = byte(sr2 >> 12)
	info2[11] = byte(sr2 >> 4)
	info2[12] = byte((sr2&0x0F)<<4 | 1<<1 | 0)
	info2[13] = byte(0xF0 | ((samples2 >> 32) & 0x0F))
	info2[14] = byte(samples2 >> 24)
	info2[15] = byte(samples2 >> 16)
	info2[16] = byte(samples2 >> 8)
	info2[17] = byte(samples2)
	buf2.Write(info2)
	buf2.Write(make([]byte, 100000))

	got2, err := Extract(bytes.NewReader(buf2.Bytes()))
	if err != nil {
		t.Fatalf("Extract failed: %v", err)
	}
	if !almostEqual(got2.Duration, 10.0, 0.001) {
		t.Errorf("Duration = %v, want 10.0", got2.Duration)
	}
	if got2.Bitrate <= 0 {
		t.Errorf("Bitrate = %d, want > 0", got2.Bitrate)
	}
}

func makeOggPage(serial uint32, seq uint32, granule uint64, headerType byte, body []byte) []byte {
	var segs []byte
	rem := len(body)
	for rem >= 255 {
		segs = append(segs, 255)
		rem -= 255
	}
	segs = append(segs, byte(rem))

	var buf bytes.Buffer
	buf.WriteString("OggS")
	buf.WriteByte(0) // version
	buf.WriteByte(headerType)
	var tmp8 [8]byte
	binary.LittleEndian.PutUint64(tmp8[:], granule)
	buf.Write(tmp8[:])
	var tmp4 [4]byte
	binary.LittleEndian.PutUint32(tmp4[:], serial)
	buf.Write(tmp4[:])
	binary.LittleEndian.PutUint32(tmp4[:], seq)
	buf.Write(tmp4[:])
	buf.Write([]byte{0, 0, 0, 0}) // CRC
	buf.WriteByte(byte(len(segs)))
	buf.Write(segs)
	buf.Write(body)
	return buf.Bytes()
}

func TestExtract_OGG_VorbisSegmentTableAndGranule(t *testing.T) {
	ident := make([]byte, 30)
	ident[0] = 0x01
	copy(ident[1:7], "vorbis")
	binary.LittleEndian.PutUint32(ident[7:11], 0)
	ident[11] = 2
	binary.LittleEndian.PutUint32(ident[12:16], 48000)

	var buf bytes.Buffer
	buf.Write(makeOggPage(0x1234, 0, 0, 0x02, ident))
	buf.Write(makeOggPage(0x1234, 1, 48000*12, 0x04, make([]byte, 400)))

	got, err := Extract(bytes.NewReader(buf.Bytes()))
	if err != nil {
		t.Fatalf("Extract failed: %v", err)
	}
	if got.Format != "ogg" {
		t.Errorf("Format = %q, want ogg", got.Format)
	}
	if got.SampleRate != 48000 {
		t.Errorf("SampleRate = %d, want 48000", got.SampleRate)
	}
	if !almostEqual(got.Duration, 12.0, 0.001) {
		t.Errorf("Duration = %v, want 12.0", got.Duration)
	}
}

func makeBox(boxType string, payload []byte) []byte {
	var buf bytes.Buffer
	var sz [4]byte
	binary.BigEndian.PutUint32(sz[:], uint32(8+len(payload)))
	buf.Write(sz[:])
	buf.WriteString(boxType)
	buf.Write(payload)
	return buf.Bytes()
}

func makeBox64(boxType string, payload []byte) []byte {
	var buf bytes.Buffer
	var sz [4]byte
	binary.BigEndian.PutUint32(sz[:], 1)
	buf.Write(sz[:])
	buf.WriteString(boxType)
	var sz64 [8]byte
	binary.BigEndian.PutUint64(sz64[:], uint64(16+len(payload)))
	buf.Write(sz64[:])
	buf.Write(payload)
	return buf.Bytes()
}

func TestExtract_MP4_MvhdV0V1AndBoxSizes(t *testing.T) {
	t.Run("v0 with extended 64-bit mdat", func(t *testing.T) {
		mvhd := make([]byte, 100)
		mvhd[0] = 0 // version 0
		binary.BigEndian.PutUint32(mvhd[4:8], 111)
		binary.BigEndian.PutUint32(mvhd[8:12], 222)
		binary.BigEndian.PutUint32(mvhd[12:16], 1000)  // timescale
		binary.BigEndian.PutUint32(mvhd[16:20], 45500) // duration = 45.5s

		var buf bytes.Buffer
		buf.Write(makeBox("ftyp", make([]byte, 16)))
		buf.Write(makeBox64("mdat", make([]byte, 1024)))
		// boxSize == 0 for moov extending to EOF
		moovBody := makeBox("mvhd", mvhd)
		buf.Write([]byte{0, 0, 0, 0})
		buf.WriteString("moov")
		buf.Write(moovBody)

		got, err := Extract(bytes.NewReader(buf.Bytes()))
		if err != nil {
			t.Fatalf("Extract failed: %v", err)
		}
		if got.Format != "m4a" {
			t.Errorf("Format = %q, want m4a", got.Format)
		}
		if !almostEqual(got.Duration, 45.5, 0.001) {
			t.Errorf("Duration = %v, want 45.5", got.Duration)
		}
	})

	t.Run("v1", func(t *testing.T) {
		mvhd := make([]byte, 112)
		mvhd[0] = 1 // version 1
		binary.BigEndian.PutUint64(mvhd[4:12], 111)
		binary.BigEndian.PutUint64(mvhd[12:20], 222)
		binary.BigEndian.PutUint32(mvhd[20:24], 44100)    // timescale
		binary.BigEndian.PutUint64(mvhd[24:32], 44100*30) // duration = 30s

		var buf bytes.Buffer
		buf.Write(makeBox("ftyp", make([]byte, 16)))
		buf.Write(makeBox("moov", makeBox("mvhd", mvhd)))

		got, err := Extract(bytes.NewReader(buf.Bytes()))
		if err != nil {
			t.Fatalf("Extract failed: %v", err)
		}
		if !almostEqual(got.Duration, 30.0, 0.001) {
			t.Errorf("Duration = %v, want 30.0", got.Duration)
		}
	})
}

func TestExtract_WAV(t *testing.T) {
	sampleRate := uint32(44100)
	channels := uint16(2)
	bitsPerSample := uint16(16)
	byteRate := sampleRate * uint32(channels) * uint32(bitsPerSample) / 8
	dataSize := int(byteRate * 2) // 2 seconds

	fmtChunk := make([]byte, 16)
	binary.LittleEndian.PutUint16(fmtChunk[0:2], 1) // PCM
	binary.LittleEndian.PutUint16(fmtChunk[2:4], channels)
	binary.LittleEndian.PutUint32(fmtChunk[4:8], sampleRate)
	binary.LittleEndian.PutUint32(fmtChunk[8:12], byteRate)
	binary.LittleEndian.PutUint16(fmtChunk[12:14], channels*bitsPerSample/8)
	binary.LittleEndian.PutUint16(fmtChunk[14:16], bitsPerSample)

	var body bytes.Buffer
	body.WriteString("WAVE")
	body.WriteString("fmt ")
	var sz [4]byte
	binary.LittleEndian.PutUint32(sz[:], uint32(len(fmtChunk)))
	body.Write(sz[:])
	body.Write(fmtChunk)

	// Odd-sized junk chunk to verify RIFF 1-byte padding handling.
	body.WriteString("JUNK")
	binary.LittleEndian.PutUint32(sz[:], 3)
	body.Write(sz[:])
	body.Write([]byte{1, 2, 3, 0})

	body.WriteString("data")
	binary.LittleEndian.PutUint32(sz[:], uint32(dataSize))
	body.Write(sz[:])
	body.Write(make([]byte, dataSize))

	var buf bytes.Buffer
	buf.WriteString("RIFF")
	binary.LittleEndian.PutUint32(sz[:], uint32(body.Len()))
	buf.Write(sz[:])
	buf.Write(body.Bytes())

	got, err := Extract(bytes.NewReader(buf.Bytes()))
	if err != nil {
		t.Fatalf("Extract failed: %v", err)
	}
	if got.Format != "wav" {
		t.Errorf("Format = %q, want wav", got.Format)
	}
	if got.SampleRate != 44100 {
		t.Errorf("SampleRate = %d, want 44100", got.SampleRate)
	}
	if !almostEqual(got.Duration, 2.0, 0.001) {
		t.Errorf("Duration = %v, want 2.0", got.Duration)
	}
	wantBitrate := int(byteRate * 8 / 1000)
	if got.Bitrate != wantBitrate {
		t.Errorf("Bitrate = %d, want %d", got.Bitrate, wantBitrate)
	}
}
