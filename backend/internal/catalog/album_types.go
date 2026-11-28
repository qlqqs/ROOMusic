package catalog

import "github.com/qlqq/roomusic/backend/internal/catalog/metadata"

// NormalizeAlbumTypes 返回首个主类型和有序的副类型。遇到未知词或相冲突的主类型时，valid 为 false。
func NormalizeAlbumTypes(values []string) (types []string, valid bool) {
	return metadata.NormalizeAlbumTypes(values)
}
