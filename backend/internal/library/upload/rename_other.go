//go:build !linux

package upload

func renameNew(oldDir int, oldName string, newDir int, newName string) error {
	return linkNew(oldDir, oldName, newDir, newName)
}
