package governance

import (
	"slices"

	"github.com/qlqq/roomusic/backend/internal/apicontract"
	"github.com/qlqq/roomusic/backend/internal/operations"
	"github.com/qlqq/roomusic/backend/internal/platform/i18n"
)

// ValidateDescriptionLanguage 用于编辑、精确读取与标记错误。
func ValidateDescriptionLanguage(lang string) error {
	if !slices.Contains(apicontract.ArtistBioLanguages(), lang) {
		return operations.Invalid("invalid_input", i18n.T("语言必须是 zh 或 en。", "The language must be zh or en."))
	}
	return nil
}
