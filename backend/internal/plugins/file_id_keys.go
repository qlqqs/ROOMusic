package plugins

import (
	"maps"
	"slices"
)

// FileIDKeys 返回本轮扫描专用的快照，包含已停用插件的声明。
func (s *Store) FileIDKeys() map[string][]string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return fileIDKeys(s.installed)
}

func fileIDKeys(items []*Source) map[string][]string {
	keys := make(map[string][]string)
	for _, item := range items {
		for _, id := range item.Manifest.FileIDs {
			for _, format := range id.Formats {
				// 文件头探测将两种 AIFF 扩展名归为同一容器。
				if format == "aif" {
					format = "aiff"
				}
				ext := "." + format
				keys[ext] = append(keys[ext], id.Key)
			}
		}
	}
	for format, values := range keys {
		slices.Sort(values)
		keys[format] = slices.Compact(values)
	}
	return keys
}

// OnFileIDKeysChanged 在服务装配时设置，通知在安装事务提交且存储解锁后执行。
func (s *Store) OnFileIDKeysChanged(notify func()) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.fileIDsChanged = notify
}

func (s *Store) publishInstalled(before map[string][]string) func() {
	s.changed(slices.Clone(s.installed))
	if s.fileIDsChanged != nil && !maps.EqualFunc(before, fileIDKeys(s.installed), slices.Equal[[]string]) {
		return s.fileIDsChanged
	}
	return nil
}

func (s *Store) unlockAndNotify(notify *func()) {
	s.mu.Unlock()
	if *notify != nil {
		(*notify)()
	}
}
