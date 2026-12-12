package tagwriteback

import (
	"encoding/binary"
	"io"
	"io/fs"
	"os"

	"github.com/qlqq/roomusic/backend/internal/library/parser"
)

type riffChunk struct {
	offset, length int64
	id3, info      bool
}

func chunks(file *os.File, size int64, order binary.ByteOrder) ([]riffChunk, error) {
	var result []riffChunk
	for offset := int64(12); offset+8 <= size; {
		var header [8]byte
		if _, err := file.ReadAt(header[:], offset); err != nil {
			return nil, err
		}
		length := int64(order.Uint32(header[4:]))
		chunk := riffChunk{offset: offset, length: 8 + length + (length & 1)}
		if offset+chunk.length > size {
			return nil, io.ErrUnexpectedEOF
		}
		switch string(header[:4]) {
		case "ID3 ", "id3 ":
			chunk.id3 = true
		case "LIST":
			if length >= 4 {
				if _, err := file.ReadAt(header[:4], offset+8); err != nil {
					return nil, err
				}
				chunk.info = string(header[:4]) == "INFO"
			}
		}
		result = append(result, chunk)
		offset += chunk.length
	}
	return result, nil
}

func singleValueID3(file *os.File, format string, size int64) (bool, error) {
	var offset int64
	switch format {
	case "mpeg":
	case "wav", "aiff":
		var order binary.ByteOrder = binary.LittleEndian
		if format == "aiff" {
			order = binary.BigEndian
		}
		list, err := chunks(file, size, order)
		if err != nil {
			return false, err
		}
		for _, chunk := range list {
			if chunk.id3 {
				offset = chunk.offset + 8
				break
			}
		}
		if offset == 0 {
			return true, nil
		}
	case "dsf":
		var raw [8]byte
		if _, err := file.ReadAt(raw[:], 20); err != nil {
			return false, err
		}
		offset = int64(binary.LittleEndian.Uint64(raw[:]))
		if offset == 0 {
			return true, nil
		}
	default:
		return false, nil
	}
	var header [4]byte
	if _, err := file.ReadAt(header[:], offset); err != nil {
		return false, err
	}
	return string(header[:]) != "ID3\x04", nil
}

func waveMetadata(file *os.File, size int64) ([]byte, error) {
	return riffMetadata(file, size, binary.LittleEndian)
}

func riffMetadata(file *os.File, size int64, order binary.ByteOrder) ([]byte, error) {
	list, err := chunks(file, size, order)
	if err != nil {
		return nil, err
	}
	var data []byte
	for _, chunk := range list {
		if !chunk.info && !chunk.id3 {
			continue
		}
		if int64(len(data))+chunk.length > 64<<20 {
			return nil, fs.ErrInvalid
		}
		start := len(data)
		data = append(data, make([]byte, chunk.length)...)
		if _, err = file.ReadAt(data[start:], chunk.offset); err != nil {
			return nil, err
		}
	}
	return data, nil
}

func metadataDigest(file *os.File, format string, size int64) (string, error) {
	var data []byte
	var err error
	switch format {
	case "wav":
		data, err = waveMetadata(file, size)
	case "aiff":
		data, err = riffMetadata(file, size, binary.BigEndian)
	case "mpeg":
		start, _, offsetErr := parser.MPEGTagOffsets(file, size)
		if offsetErr != nil {
			return "", offsetErr
		}
		data = make([]byte, size-start)
		_, err = file.ReadAt(data, start)
	default:
		return "", nil
	}
	if err != nil {
		return "", err
	}
	return digest(data), nil
}

func (original *snapshot) captureTails(file *os.File, size int64) error {
	start, footer, err := parser.MPEGTagOffsets(file, size)
	if err != nil {
		return err
	}
	original.APE = make([]byte, footer-start)
	original.ID3v1 = make([]byte, size-footer)
	if _, err = file.ReadAt(original.APE, start); err != nil {
		return err
	}
	_, err = file.ReadAt(original.ID3v1, footer)
	return err
}

func (original *snapshot) restoreTails(file *os.File) error {
	info, err := file.Stat()
	if err != nil {
		return err
	}
	start, _, err := parser.MPEGTagOffsets(file, info.Size())
	if err != nil {
		return err
	}
	for _, data := range [][]byte{original.APE, original.ID3v1} {
		if _, err = file.WriteAt(data, start); err != nil {
			return err
		}
		start += int64(len(data))
	}
	return file.Truncate(start)
}

func restoreWave(file *os.File, size int64, data []byte) error {
	list, err := chunks(file, size, binary.LittleEndian)
	if err != nil {
		return err
	}
	offset := size
	for index := len(list) - 1; index >= 0; index-- {
		chunk := list[index]
		if !chunk.info && !chunk.id3 {
			continue
		}
		if chunk.offset+chunk.length == offset {
			offset = chunk.offset
			continue
		}
		// 中间块原位清空，避免移动其后的整段音频。
		if _, err = file.WriteAt([]byte("JUNK"), chunk.offset); err != nil {
			return err
		}
		var empty [32768]byte
		for pos := chunk.offset + 8; pos < chunk.offset+chunk.length; pos += int64(len(empty)) {
			if _, err = file.WriteAt(empty[:min(int64(len(empty)), chunk.offset+chunk.length-pos)], pos); err != nil {
				return err
			}
		}
	}
	if _, err = file.WriteAt(data, offset); err != nil {
		return err
	}
	offset += int64(len(data))
	if offset-8 > 1<<32-1 {
		return fs.ErrInvalid
	}
	if err = file.Truncate(offset); err != nil {
		return err
	}
	var length [4]byte
	binary.LittleEndian.PutUint32(length[:], uint32(offset-8))
	_, err = file.WriteAt(length[:], 4)
	return err
}
