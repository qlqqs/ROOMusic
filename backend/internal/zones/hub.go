package zones

import (
	"encoding/json"
	"strings"
	"sync"
)

// Message 保存不可变的 JSON 副本，订阅者不能修改控制面的内存状态。
type Message struct {
	Kind string
	Data json.RawMessage
}

// ApplyToOutput 判断事件是否影响此输出，并更新它所见的播放区。
func (msg Message) ApplyToOutput(zone *Zone, zoneID, deviceID string) bool {
	switch msg.Kind {
	case "snapshot":
		var snapshot Snapshot
		if json.Unmarshal(msg.Data, &snapshot) != nil {
			return false
		}
		for _, z := range snapshot.Zones {
			if z.ZoneID == zoneID {
				*zone = z
				return true
			}
		}
	case "zone":
		var update struct{ Zone Zone }
		if json.Unmarshal(msg.Data, &update) == nil && update.Zone.ZoneID == zoneID && update.Zone.Revision >= zone.Revision {
			*zone = update.Zone
			return true
		}
	case "device":
		var update struct{ Device Device }
		if json.Unmarshal(msg.Data, &update) == nil && update.Device.DeviceID == deviceID {
			return true
		}
	}
	return false
}

type Hub struct {
	mu          sync.Mutex
	subscribers map[string]map[*Subscription]struct{}
	closed      bool
}
type Subscription struct {
	Events  <-chan Message
	Done    <-chan struct{}
	done    chan struct{}
	detach  func()
	channel chan Message
	hub     *Hub
	userID  string
}

func NewHub() *Hub { return &Hub{subscribers: map[string]map[*Subscription]struct{}{}} }
func (h *Hub) Subscribe(userID string) *Subscription {
	h.mu.Lock()
	defer h.mu.Unlock()
	ch := make(chan Message, 64)
	done := make(chan struct{})
	sub := &Subscription{Events: ch, channel: ch, hub: h, userID: userID, Done: done, done: done}
	if h.closed {
		close(ch)
		close(done)
		return sub
	}
	if h.subscribers[userID] == nil {
		h.subscribers[userID] = map[*Subscription]struct{}{}
	}
	h.subscribers[userID][sub] = struct{}{}
	return sub
}
func (sub *Subscription) Close() {
	h := sub.hub
	h.mu.Lock()
	defer h.mu.Unlock()
	h.remove(sub)
}
func (h *Hub) remove(sub *Subscription) {
	group := h.subscribers[sub.userID]
	if _, ok := group[sub]; ok {
		delete(group, sub)
		close(sub.channel)
		close(sub.done)
		if sub.detach != nil {
			sub.detach()
			sub.detach = nil
		}
		if len(group) == 0 {
			delete(h.subscribers, sub.userID)
		}
	}
}

// Publish 不等待消费者；满缓冲关闭订阅，SSE 据此结束连接。
func (h *Hub) Publish(userID, kind string, data any) error {
	encoded, err := json.Marshal(data)
	if err != nil {
		return err
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	for sub := range h.subscribers[userID] {
		msg := Message{Kind: kind, Data: append(json.RawMessage(nil), encoded...)}
		select {
		case sub.channel <- msg:
		default:
			h.remove(sub)
		}
	}
	return nil
}
func (h *Hub) Close() {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.closed {
		return
	}
	h.closed = true
	for _, group := range h.subscribers {
		for sub := range group {
			h.remove(sub)
		}
	}
}
func (s *Service) Subscribe(userID string) *Subscription {
	return s.hub.Subscribe(strings.ToLower(userID))
}
func (s *Service) publish(userID, kind string, data any) {
	if err := s.hub.Publish(userID, kind, data); err != nil {
		s.reportAsync("publish_"+kind, userID, "", err)
	}
}
func (s *Service) publishZone(userID string, zone Zone) {
	s.publish(userID, "zone", struct {
		Zone Zone `json:"zone"`
	}{zone})
}
func (s *Service) publishQueue(userID, zoneID string, change *QueueChange) {
	if change != nil {
		s.publish(userID, "queue", struct {
			ZoneID string       `json:"zone_id"`
			Change *QueueChange `json:"change"`
		}{zoneID, change})
	}
}
func (s *Service) publishDevice(userID string, device Device) {
	s.publish(userID, "device", struct {
		Device Device `json:"device"`
	}{device})
}

// 首条快照与注册在同一 hub 临界区内完成。
func (h *Hub) subscribeSnapshot(userID string, snapshot Snapshot, detach func()) (*Subscription, error) {
	encoded, err := json.Marshal(snapshot)
	if err != nil {
		return nil, err
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.closed {
		return nil, ErrClosed
	}
	ch := make(chan Message, 64)
	done := make(chan struct{})
	sub := &Subscription{Events: ch, channel: ch, Done: done, done: done, hub: h, userID: userID, detach: detach}
	ch <- Message{Kind: "snapshot", Data: encoded}
	if h.subscribers[userID] == nil {
		h.subscribers[userID] = map[*Subscription]struct{}{}
	}
	h.subscribers[userID][sub] = struct{}{}
	return sub, nil
}
