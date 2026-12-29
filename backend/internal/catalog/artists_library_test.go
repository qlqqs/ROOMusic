package catalog

import (
	"math/bits"
	"slices"
	"testing"
	"unsafe"
)

// 缓存长期驻留：每位艺人一项加三种顺序的下标，15 万艺人不超过 10 MB。
func TestArtistLibraryMemory(t *testing.T) {
	const orders = 3
	entry := unsafe.Sizeof(artistEntry{})
	perArtist := entry + orders*unsafe.Sizeof(int32(0))
	if entry != 28 || perArtist != 40 {
		t.Errorf("每项 %d 字节，加下标 %d 字节，期望 28 和 40", entry, perArtist)
	}
	const artists = 150_000
	if total := perArtist * artists; total > 10_000_000 {
		t.Errorf("%d 位艺人占 %d 字节", artists, total)
	}
	// 构建后的切片不留富余容量，否则上面的估算不成立。
	lib := &artistLibrary{entries: make([]artistEntry, 1000)}
	order := make([]int32, 0, 4096)
	for i := range lib.entries {
		order = append(order, int32(i))
	}
	if got := lib.sorted(order, func(a, b *artistEntry) int { return 0 }); len(got) != 1000 || cap(got) > 1100 {
		t.Errorf("顺序长 %d，容量 %d", len(got), cap(got))
	}
}

func TestArtistLibraryRolesAndInitials(t *testing.T) {
	var all uint16
	for _, role := range artistRoles {
		mask := artistRoleMask(role)
		if bits.OnesCount16(mask) != 1 || all&mask != 0 {
			t.Errorf("角色 %s 的位 %b 与其他角色重叠", role, mask)
		}
		all |= mask
	}
	if artistRoleMask("") != 0 || artistRoleMask("unknown") != 0 {
		t.Error("词表之外的角色不能占位")
	}
	groups := []string{}
	for letter := 'A'; letter <= 'Z'; letter++ {
		groups = append(groups, string(letter))
	}
	groups = append(groups, "kana", "#")
	ranks := []uint8{}
	for _, group := range groups {
		rank, ok := artistInitialRank(group)
		if !ok {
			t.Errorf("首字母 %q 没有次序", group)
		}
		ranks = append(ranks, rank)
	}
	if !slices.IsSorted(ranks) || len(slices.Compact(ranks)) != len(groups) {
		t.Errorf("首字母次序 %v 不是 A–Z、假名、其他", ranks)
	}
}
