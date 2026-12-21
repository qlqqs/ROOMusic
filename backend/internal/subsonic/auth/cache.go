package auth

import (
	"crypto/sha256"
	"crypto/subtle"
	"sync"
	"time"

	"github.com/qlqq/roomusic/backend/internal/identity"
)

type passwordEntry struct {
	hash  [32]byte
	proof [32]byte
	until time.Time
}

type passwordCache struct {
	mu         sync.Mutex
	entries    map[string]passwordEntry
	generation uint64
	nextSweep  time.Time
}

// hit 只查已核对过的结果，不做 bcrypt；有效期固定 5 分钟，命中不续期。
func (c *passwordCache) hit(id, hash, password string) bool {
	found, _ := c.lookup(id, hash, password, time.Now())
	return found
}

// verify 未命中时做一次 bcrypt，通过后写入缓存；期间有 forget 或 clear 就不写入。
func (c *passwordCache) verify(id, hash, password string) bool {
	now := time.Now()
	found, generation := c.lookup(id, hash, password, now)
	if found {
		return true
	}
	if !identity.VerifyPassword(hash, password) {
		return false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if generation == c.generation {
		if c.entries == nil {
			c.entries = make(map[string]passwordEntry)
		}
		c.entries[id] = passwordEntry{sha256.Sum256([]byte(hash)), passwordProof(hash, password), now.Add(5 * time.Minute)}
	}
	return true
}

func (c *passwordCache) lookup(id, hash, password string, now time.Time) (bool, uint64) {
	c.mu.Lock()
	if !now.Before(c.nextSweep) {
		for key, entry := range c.entries {
			if !now.Before(entry.until) {
				delete(c.entries, key)
			}
		}
		c.nextSweep = now.Add(time.Minute)
	}
	entry, found := c.entries[id]
	generation := c.generation
	c.mu.Unlock()
	proof := passwordProof(hash, password)
	return found && entry.hash == sha256.Sum256([]byte(hash)) && now.Before(entry.until) && subtle.ConstantTimeCompare(proof[:], entry.proof[:]) == 1, generation
}

func passwordProof(hash, password string) [32]byte {
	return sha256.Sum256([]byte(hash + "\x00" + password))
}

func (c *passwordCache) clear() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.generation++
	clear(c.entries)
}

func (c *passwordCache) forget(id string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.generation++
	delete(c.entries, id)
}
