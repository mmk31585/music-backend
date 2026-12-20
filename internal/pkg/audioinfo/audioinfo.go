package audioinfo

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"io"
)

type Info struct {
	Format     string
	Duration   float64
	Bitrate    int
	SampleRate int
}

var mp3BitrateTable = [4][3][16]int{
	{},
	{
		{0, 32, 64, 96, 128, 160, 192, 224, 256, 288, 320, 352, 384, 416, 448, 0},
		{0, 32, 48, 56, 64, 80, 96, 112, 128, 160, 192, 224, 256, 320, 384, 0},
		{0, 32, 40, 48, 56, 64, 80, 96, 112, 128, 160, 192, 224, 256, 320, 0},
	},
	{
		{0, 32, 48, 56, 64, 80, 96, 112, 128, 144, 160, 176, 192, 224, 256, 0},
		{0, 8, 16, 24, 32, 40, 48, 56, 64, 80, 96, 112, 128, 144, 160, 0},
		{0, 8, 16, 24, 32, 40, 48, 56, 64, 80, 96, 112, 128, 144, 160, 0},
	},
	{
		{0, 32, 48, 56, 64, 80, 96, 112, 128, 144, 160, 176, 192, 224, 256, 0},
		{0, 8, 16, 24, 32, 40, 48, 56, 64, 80, 96, 112, 128, 144, 160, 0},
		{0, 8, 16, 24, 32, 40, 48, 56, 64, 80, 96, 112, 128, 144, 160, 0},
	},
}

var mp3SampleRateTable = [4][4]int{
	{},
	{44100, 48000, 32000, 0},
	{22050, 24000, 16000, 0},
	{11025, 12000, 8000, 0},
}

func Extract(r io.ReadSeeker) (*Info, error) {
	header := make([]byte, 12)
	n, err := io.ReadFull(r, header)
	if err != nil && err != io.ErrUnexpectedEOF {
		return nil, fmt.Errorf("cannot read header: %w", err)
	}
	header = header[:n]
	if len(header) < 10 {
		return nil, fmt.Errorf("cannot read header: file too short (%d bytes)", len(header))
	}

	if _, err := r.Seek(0, io.SeekStart); err != nil {
		return nil, fmt.Errorf("seek error: %w", err)
	}

	if bytes.HasPrefix(header, []byte("ID3")) {
		return extractMP3WithID3(r, header)
	}

	if bytes.HasPrefix(header, []byte("fLaC")) {
		return extractFLAC(r)
	}

	if bytes.HasPrefix(header, []byte("OggS")) {
		return extractOGG(r)
	}

	if len(header) >= 12 && bytes.Equal(header[0:4], []byte("RIFF")) && bytes.Equal(header[8:12], []byte("WAVE")) {
		return extractWAV(r)
	}

	if len(header) >= 8 && (bytes.Equal(header[4:8], []byte("ftyp")) || bytes.Equal(header[4:8], []byte("moov"))) {
		return extractMP4(r)
	}

	if header[0] == 0xFF && (header[1]&0xE0) == 0xE0 {
		return extractMP3Raw(r)
	}

	return nil, fmt.Errorf("unsupported or unknown audio format")
}

func extractMP3WithID3(r io.ReadSeeker, header []byte) (*Info, error) {
	tagSize := int64(header[6]&0x7F)<<21 | int64(header[7]&0x7F)<<14 | int64(header[8]&0x7F)<<7 | int64(header[9]&0x7F)
	tagSize += 10
	if header[5]&0x10 != 0 {
		tagSize += 10
	}

	offset, frameHeader, err := findMPEGSync(r, tagSize)
	if err != nil {
		return nil, fmt.Errorf("find MPEG frame after ID3 tag: %w", err)
	}

	return parseMPEG(r, offset, frameHeader)
}

func extractMP3Raw(r io.ReadSeeker) (*Info, error) {
	offset, frameHeader, err := findMPEGSync(r, 0)
	if err != nil {
		return nil, err
	}
	return parseMPEG(r, offset, frameHeader)
}

func findMPEGSync(r io.ReadSeeker, startOffset int64) (int64, []byte, error) {
	if _, err := r.Seek(startOffset, io.SeekStart); err != nil {
		return 0, nil, fmt.Errorf("seek past ID3 tag: %w", err)
	}

	const maxScan = 64 * 1024
	buf := make([]byte, maxScan)
	n, err := io.ReadFull(r, buf)
	if err != nil && err != io.EOF && err != io.ErrUnexpectedEOF {
		return 0, nil, fmt.Errorf("scan for MPEG sync: %w", err)
	}
	buf = buf[:n]

	for i := 0; i+4 <= len(buf); i++ {
		if buf[i] != 0xFF || (buf[i+1]&0xE0) != 0xE0 {
			continue
		}
		if _, err := decodeMPEGHeader(buf[i : i+4]); err == nil {
			absOffset := startOffset + int64(i)
			if _, err := r.Seek(absOffset+4, io.SeekStart); err != nil {
				return 0, nil, fmt.Errorf("seek past MPEG header: %w", err)
			}
			frameHeader := make([]byte, 4)
			copy(frameHeader, buf[i:i+4])
			return absOffset, frameHeader, nil
		}
	}

	return 0, nil, fmt.Errorf("invalid MPEG sync word")
}

type mpegHeader struct {
	version         int
	layer           int
	protection      int
	bitrate         int
	sampleRate      int
	padding         int
	channelMode     int
	samplesPerFrame int
	sideInfoLen     int
}

func decodeMPEGHeader(frameHeader []byte) (mpegHeader, error) {
	if len(frameHeader) < 4 || frameHeader[0] != 0xFF || (frameHeader[1]&0xE0) != 0xE0 {
		return mpegHeader{}, fmt.Errorf("invalid MPEG sync word")
	}

	h := binary.BigEndian.Uint32(frameHeader[:4])
	version := int((h >> 19) & 0x3)
	layer := int((h >> 17) & 0x3)
	protection := int((h >> 16) & 0x1)
	bitrateIdx := int((h >> 12) & 0xF)
	sampleRateIdx := int((h >> 10) & 0x3)
	padding := int((h >> 9) & 0x1)
	channelMode := int((h >> 6) & 0x3)

	if version == 1 || layer == 0 {
		return mpegHeader{}, fmt.Errorf("unsupported MPEG version/layer")
	}

	verIdx := mpegVersionIndex(version)
	layerIdx := mpegLayerIndex(layer)

	bitrate := mp3BitrateTable[verIdx][layerIdx-1][bitrateIdx]
	sampleRate := mp3SampleRateTable[verIdx][sampleRateIdx]
	if bitrate == 0 || sampleRate == 0 {
		return mpegHeader{}, fmt.Errorf("invalid bitrate or sample rate in MPEG header")
	}

	samplesPerFrame := mpegSamplesPerFrame(version, layer)
	if samplesPerFrame == 0 {
		return mpegHeader{}, fmt.Errorf("unsupported MPEG samples per frame")
	}

	sideInfoLen := mpegSideInfoLength(version, channelMode)

	return mpegHeader{
		version:         version,
		layer:           layer,
		protection:      protection,
		bitrate:         bitrate,
		sampleRate:      sampleRate,
		padding:         padding,
		channelMode:     channelMode,
		samplesPerFrame: samplesPerFrame,
		sideInfoLen:     sideInfoLen,
	}, nil
}

func parseMPEG(r io.ReadSeeker, offset int64, frameHeader []byte) (*Info, error) {
	hdr, err := decodeMPEGHeader(frameHeader)
	if err != nil {
		return nil, err
	}

	skip := int64(hdr.sideInfoLen)
	if hdr.protection == 0 {
		skip += 2
	}

	if _, err := r.Seek(offset+4+skip, io.SeekStart); err == nil {
		xingBuf := make([]byte, 4)
		if _, readErr := io.ReadFull(r, xingBuf); readErr == nil {
			if string(xingBuf) == "Xing" || string(xingBuf) == "Info" {
				return parseXingHeader(r, hdr, offset)
			}
		}
	}

	return mpegCBRFallback(r, hdr, offset)
}

func mpegCBRFallback(r io.ReadSeeker, hdr mpegHeader, offset int64) (*Info, error) {
	totalSize, err := r.Seek(0, io.SeekEnd)
	if err != nil {
		return nil, fmt.Errorf("seek end: %w", err)
	}

	audioSize := totalSize - offset
	if audioSize <= 0 {
		return nil, fmt.Errorf("no audio data found")
	}

	duration := float64(audioSize) * 8 / float64(hdr.bitrate*1000)

	return &Info{
		Format:     "mp3",
		Duration:   duration,
		Bitrate:    hdr.bitrate,
		SampleRate: hdr.sampleRate,
	}, nil
}

func mpegVersionIndex(version int) int {
	switch version {
	case 3:
		return 1
	case 2:
		return 2
	default:
		return 3
	}
}

func mpegLayerIndex(layer int) int {
	switch layer {
	case 3:
		return 1
	case 2:
		return 2
	case 1:
		return 3
	default:
		return 0
	}
}

func mpegSamplesPerFrame(version, layer int) int {
	switch layer {
	case 3: // Layer I
		return 384
	case 2: // Layer II
		return 1152
	case 1: // Layer III
		if version == 3 {
			return 1152
		}
		return 576
	default:
		return 0
	}
}

func mpegSideInfoLength(version, channelMode int) int {
	if version == 3 { // MPEG 1
		if channelMode == 3 {
			return 17
		}
		return 32
	}
	// MPEG 2 / MPEG 2.5
	if channelMode == 3 {
		return 9
	}
	return 17
}

func parseXingHeader(r io.ReadSeeker, hdr mpegHeader, offset int64) (*Info, error) {
	flagBuf := make([]byte, 4)
	if _, err := io.ReadFull(r, flagBuf); err != nil {
		return mpegCBRFallback(r, hdr, offset)
	}

	flags := binary.BigEndian.Uint32(flagBuf)
	var frames uint32
	if flags&0x01 != 0 {
		frameBuf := make([]byte, 4)
		if _, err := io.ReadFull(r, frameBuf); err != nil {
			return mpegCBRFallback(r, hdr, offset)
		}
		frames = binary.BigEndian.Uint32(frameBuf)
	}

	var vbrBytes uint32
	if flags&0x02 != 0 {
		byteBuf := make([]byte, 4)
		if _, err := io.ReadFull(r, byteBuf); err == nil {
			vbrBytes = binary.BigEndian.Uint32(byteBuf)
		}
	}

	if frames > 0 && hdr.sampleRate > 0 {
		duration := float64(frames) * float64(hdr.samplesPerFrame) / float64(hdr.sampleRate)
		bitrate := hdr.bitrate
		if vbrBytes > 0 && duration > 0 {
			if avg := int(float64(vbrBytes) * 8 / duration / 1000); avg > 0 {
				bitrate = avg
			}
		}
		return &Info{
			Format:     "mp3",
			Duration:   duration,
			Bitrate:    bitrate,
			SampleRate: hdr.sampleRate,
		}, nil
	}

	return mpegCBRFallback(r, hdr, offset)
}

func extractFLAC(r io.ReadSeeker) (*Info, error) {
	streamInfo := make([]byte, 42)
	if _, err := io.ReadFull(r, streamInfo); err != nil {
		return nil, fmt.Errorf("cannot read FLAC STREAMINFO: %w", err)
	}

	if string(streamInfo[:4]) != "fLaC" {
		return nil, fmt.Errorf("invalid FLAC header")
	}

	blockHeader := streamInfo[4:8]
	blockType := blockHeader[0] & 0x7F

	if blockType != 0 {
		return nil, fmt.Errorf("first block is not STREAMINFO")
	}

	info := streamInfo[8:42]
	sampleRate := int(uint32(info[10])<<12 | uint32(info[11])<<4 | uint32(info[12])>>4)
	totalSamples := int64(binary.BigEndian.Uint64([]byte{0, 0, 0, info[13], info[14], info[15], info[16], info[17]}) & 0x0FFFFFFFFF)

	if sampleRate == 0 {
		return nil, fmt.Errorf("invalid FLAC sample rate")
	}

	var duration float64
	if totalSamples > 0 {
		duration = float64(totalSamples) / float64(sampleRate)
	}

	var bitrate int
	if duration > 0 {
		if totalSize, err := r.Seek(0, io.SeekEnd); err == nil && totalSize > 0 {
			bitrate = int(float64(totalSize) * 8 / duration / 1000)
		}
	}

	return &Info{
		Format:     "flac",
		Duration:   duration,
		Bitrate:    bitrate,
		SampleRate: sampleRate,
	}, nil
}

func extractOGG(r io.ReadSeeker) (*Info, error) {
	pageHdr := make([]byte, 27)
	if _, err := io.ReadFull(r, pageHdr); err != nil {
		return nil, fmt.Errorf("cannot read OGG page header: %w", err)
	}
	if string(pageHdr[0:4]) != "OggS" {
		return nil, fmt.Errorf("invalid OGG header")
	}

	serial := binary.LittleEndian.Uint32(pageHdr[14:18])
	numSegments := int(pageHdr[26])
	segTable := make([]byte, numSegments)
	if _, err := io.ReadFull(r, segTable); err != nil {
		return nil, fmt.Errorf("cannot read OGG segment table: %w", err)
	}

	var bodyLen int
	for _, seg := range segTable {
		bodyLen += int(seg)
	}
	body := make([]byte, bodyLen)
	if _, err := io.ReadFull(r, body); err != nil {
		return nil, fmt.Errorf("cannot read OGG identification header: %w", err)
	}

	if len(body) < 16 || body[0] != 0x01 || string(body[1:7]) != "vorbis" {
		return nil, fmt.Errorf("invalid OGG Vorbis identification header")
	}

	sampleRate := int(binary.LittleEndian.Uint32(body[12:16]))
	if sampleRate == 0 {
		return nil, fmt.Errorf("invalid OGG sample rate")
	}

	totalSize, err := r.Seek(0, io.SeekEnd)
	if err != nil {
		return nil, fmt.Errorf("seek end: %w", err)
	}

	const maxOggPageSize = 65536
	tailSize := totalSize
	if tailSize > maxOggPageSize {
		tailSize = maxOggPageSize
	}
	if _, err := r.Seek(totalSize-tailSize, io.SeekStart); err != nil {
		return nil, fmt.Errorf("seek OGG tail: %w", err)
	}
	tail := make([]byte, tailSize)
	if _, err := io.ReadFull(r, tail); err != nil {
		return nil, fmt.Errorf("read OGG tail: %w", err)
	}

	var duration float64
	const noGranule = ^uint64(0)
	for pos := len(tail) - 27; pos >= 0; pos-- {
		if tail[pos] != 'O' || tail[pos+1] != 'g' || tail[pos+2] != 'g' || tail[pos+3] != 'S' {
			continue
		}
		if tail[pos+4] != 0 {
			continue
		}
		nSeg := int(tail[pos+26])
		if pos+27+nSeg > len(tail) {
			continue
		}
		pageBodyLen := 0
		for i := 0; i < nSeg; i++ {
			pageBodyLen += int(tail[pos+27+i])
		}
		if pos+27+nSeg+pageBodyLen > len(tail) {
			continue
		}
		if binary.LittleEndian.Uint32(tail[pos+14:pos+18]) != serial {
			continue
		}
		granule := binary.LittleEndian.Uint64(tail[pos+6 : pos+14])
		if granule == noGranule || granule == 0 {
			continue
		}
		duration = float64(granule) / float64(sampleRate)
		break
	}

	var bitrate int
	if duration > 0 && totalSize > 0 {
		bitrate = int(float64(totalSize) * 8 / duration / 1000)
	}

	return &Info{
		Format:     "ogg",
		Duration:   duration,
		Bitrate:    bitrate,
		SampleRate: sampleRate,
	}, nil
}

func extractWAV(r io.ReadSeeker) (*Info, error) {
	totalSize, err := r.Seek(0, io.SeekEnd)
	if err != nil {
		return nil, fmt.Errorf("seek end: %w", err)
	}
	if _, err := r.Seek(12, io.SeekStart); err != nil {
		return nil, fmt.Errorf("seek WAV chunks: %w", err)
	}

	var (
		hasFmt        bool
		hasData       bool
		sampleRate    uint32
		byteRate      uint32
		numChannels   uint16
		bitsPerSample uint16
		dataSize      int64
	)

	chunkHdr := make([]byte, 8)
	pos := int64(12)
	for pos+8 <= totalSize {
		if _, err := r.Seek(pos, io.SeekStart); err != nil {
			return nil, fmt.Errorf("seek WAV chunk: %w", err)
		}
		if _, err := io.ReadFull(r, chunkHdr); err != nil {
			break
		}

		chunkID := string(chunkHdr[0:4])
		chunkSize := int64(binary.LittleEndian.Uint32(chunkHdr[4:8]))
		dataStart := pos + 8

		switch chunkID {
		case "fmt ":
			if chunkSize < 16 || dataStart+16 > totalSize {
				return nil, fmt.Errorf("invalid WAV fmt chunk")
			}
			fmtBuf := make([]byte, 16)
			if _, err := io.ReadFull(r, fmtBuf); err != nil {
				return nil, fmt.Errorf("read WAV fmt chunk: %w", err)
			}
			numChannels = binary.LittleEndian.Uint16(fmtBuf[2:4])
			sampleRate = binary.LittleEndian.Uint32(fmtBuf[4:8])
			byteRate = binary.LittleEndian.Uint32(fmtBuf[8:12])
			bitsPerSample = binary.LittleEndian.Uint16(fmtBuf[14:16])
			hasFmt = true
		case "data":
			if chunkSize == 0xFFFFFFFF || dataStart+chunkSize > totalSize {
				dataSize = totalSize - dataStart
			} else {
				dataSize = chunkSize
			}
			hasData = true
		}

		if hasFmt && hasData {
			break
		}

		paddedSize := chunkSize
		if paddedSize%2 == 1 {
			paddedSize++
		}
		nextPos := dataStart + paddedSize
		if nextPos <= pos {
			break
		}
		pos = nextPos
	}

	if !hasFmt || !hasData {
		return nil, fmt.Errorf("missing WAV fmt or data chunk")
	}

	if byteRate == 0 && sampleRate > 0 && numChannels > 0 && bitsPerSample > 0 {
		byteRate = sampleRate * uint32(numChannels) * uint32(bitsPerSample) / 8
	}
	if byteRate == 0 {
		return nil, fmt.Errorf("invalid WAV byte rate")
	}

	duration := float64(dataSize) / float64(byteRate)
	bitrate := int(uint64(byteRate) * 8 / 1000)

	return &Info{
		Format:     "wav",
		Duration:   duration,
		Bitrate:    bitrate,
		SampleRate: int(sampleRate),
	}, nil
}

func extractMP4(r io.ReadSeeker) (*Info, error) {
	totalSize, err := r.Seek(0, io.SeekEnd)
	if err != nil {
		return nil, fmt.Errorf("seek end: %w", err)
	}

	timescale, duration, ok := walkMP4Boxes(r, 0, totalSize)
	if !ok || timescale == 0 {
		return nil, fmt.Errorf("MP4 mvhd box not found or invalid timescale")
	}

	durSec := float64(duration) / float64(timescale)
	bitrate := 0
	if durSec > 0 && totalSize > 0 {
		bitrate = int(float64(totalSize) * 8 / durSec / 1000)
	}

	return &Info{
		Format:   "m4a",
		Duration: durSec,
		Bitrate:  bitrate,
	}, nil
}

func walkMP4Boxes(r io.ReadSeeker, start, end int64) (uint32, uint64, bool) {
	pos := start
	hdr := make([]byte, 8)
	ext := make([]byte, 8)

	for pos+8 <= end {
		if _, err := r.Seek(pos, io.SeekStart); err != nil {
			return 0, 0, false
		}
		if _, err := io.ReadFull(r, hdr); err != nil {
			return 0, 0, false
		}

		size32 := binary.BigEndian.Uint32(hdr[0:4])
		boxType := string(hdr[4:8])
		headerSize := int64(8)
		boxSize := int64(size32)

		if boxSize == 1 {
			if pos+16 > end {
				return 0, 0, false
			}
			if _, err := io.ReadFull(r, ext); err != nil {
				return 0, 0, false
			}
			u64 := binary.BigEndian.Uint64(ext)
			if u64 < 16 || u64 > uint64(end-pos) {
				return 0, 0, false
			}
			boxSize = int64(u64)
			headerSize = 16
		} else if boxSize == 0 {
			boxSize = end - pos
		} else if boxSize < 8 {
			return 0, 0, false
		}

		boxEnd := pos + boxSize
		if boxEnd <= pos || boxEnd > end {
			return 0, 0, false
		}

		switch boxType {
		case "moov":
			if ts, dur, ok := walkMP4Boxes(r, pos+headerSize, boxEnd); ok {
				return ts, dur, true
			}
		case "mvhd":
			payloadLen := boxSize - headerSize
			if payloadLen < 20 {
				return 0, 0, false
			}
			toRead := payloadLen
			if toRead > 32 {
				toRead = 32
			}
			payload := make([]byte, toRead)
			if _, err := io.ReadFull(r, payload); err != nil {
				return 0, 0, false
			}
			version := payload[0]
			if version == 0 {
				timescale := binary.BigEndian.Uint32(payload[12:16])
				duration := uint64(binary.BigEndian.Uint32(payload[16:20]))
				return timescale, duration, true
			}
			if version == 1 && len(payload) >= 32 {
				timescale := binary.BigEndian.Uint32(payload[20:24])
				duration := binary.BigEndian.Uint64(payload[24:32])
				return timescale, duration, true
			}
			return 0, 0, false
		}

		pos = boxEnd
	}
	return 0, 0, false
}
