package artwork

import "sync"

// knownGeneration 是一代记录的上限，两代合计约 6 万项、十几 MB。
const knownGeneration = 30_000

// knownResources 有界地记住确认存在的资源（ID → MIME 类型），让“未修改”的答复不必查库。
// 记录分两代：新的一代记满后换代，再上一代整体丢弃，最近用过的会搬进新的一代。
type knownResources struct {
	mu            sync.Mutex
	epoch         uint64
	recent, older map[string]string
}

// current 返回删除次数，查库之前取，写回时交给 add。
func (k *knownResources) current() uint64 {
	k.mu.Lock()
	defer k.mu.Unlock()
	return k.epoch
}

// add 记下查库确认的资源。查库期间有封面被删除时不记：查到的可能正是被删的那一个。
func (k *knownResources) add(epoch uint64, resource Resource) {
	k.mu.Lock()
	defer k.mu.Unlock()
	if epoch == k.epoch {
		k.put(resource.ID, resource.MIMEType)
	}
}

func (k *knownResources) get(id string) (Resource, bool) {
	k.mu.Lock()
	defer k.mu.Unlock()
	mime, ok := k.recent[id]
	if !ok {
		if mime, ok = k.older[id]; ok {
			k.put(id, mime)
		}
	}
	return Resource{ID: id, MIMEType: mime}, ok
}

func (k *knownResources) forget(id string) {
	k.mu.Lock()
	defer k.mu.Unlock()
	k.epoch++
	delete(k.recent, id)
	delete(k.older, id)
}

func (k *knownResources) put(id, mime string) {
	if k.recent == nil || len(k.recent) >= knownGeneration {
		k.older, k.recent = k.recent, make(map[string]string)
	}
	k.recent[id] = mime
}
