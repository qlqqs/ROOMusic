package library

import (
	"os"
	"path/filepath"

	"github.com/qlqq/roomusic/backend/internal/library/parser"
)

// sidecarLyricsIndex 只保留当前音频目录的歌词文件名；遍历返回父目录时重建，不缓存歌词内容。
type sidecarLyricsIndex struct {
	directory string
	lyrics    parser.ExternalLyricsIndex
}

func (index *sidecarLyricsIndex) enterDirectory(root, directory string) {
	if index.directory == directory {
		return
	}
	index.directory = directory
	index.lyrics = parser.ExternalLyricsIndex{}
	info, err := os.Lstat(directory)
	if err != nil || !info.IsDir() || !isWithin(root, directory) {
		return
	}
	entries, err := os.ReadDir(directory)
	if err != nil {
		return
	}
	for _, entry := range entries {
		index.lyrics.Add(entry.Name())
	}
}

func (index *sidecarLyricsIndex) read(root, audioPath string, filter scanFilter) string {
	directory := filepath.Dir(audioPath)
	index.enterDirectory(root, directory)
	name, ok := index.lyrics.Lookup(filepath.Base(audioPath))
	if !ok {
		return ""
	}
	if filter.skipFile(name) {
		return ""
	}
	data, err := readRegularFile(filepath.Join(directory, name), parser.MaxExternalLyricsBytes)
	if err != nil || len(data) == 0 {
		return ""
	}
	text, ok := parser.DecodeExternalLyrics(data)
	if !ok {
		return ""
	}
	return text
}
