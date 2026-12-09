package ptp

import (
	"context"
	"crypto/rand"
	"errors"
	"log/slog"
	"net/netip"
	"sync"
	"syscall"
	"time"

	"github.com/qlqq/roomusic/backend/internal/devices/lan"
)

// Clock 保存本机和局域网接收端的时钟快照。
type Clock struct {
	mu     sync.RWMutex
	status Status
	peers  map[netip.Addr]Status
}

func (c *Clock) publish(status Status, peers map[netip.Addr]Status) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.status, c.peers = status, peers
}

func (c *Clock) Status() Status {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.status
}

func (c *Clock) PeerStatus(peer netip.Addr) (Status, error) {
	if !lan.IsLANAddress(peer) {
		return Status{}, errors.New("PTP 接收端必须为局域网 IPv4 地址")
	}
	c.mu.RLock()
	defer c.mu.RUnlock()
	if specific, ok := c.peers[peer]; ok {
		return specific, nil
	}
	if c.status.Available {
		return Status{ClockID: c.status.ClockID, Reason: "peer_unknown"}, nil
	}
	return c.status, nil
}

// Start 启动时钟，直到应用的生命周期结束。
func Start(ctx context.Context, logger *slog.Logger) *Clock {
	if err := raiseBindCapability(); err != nil {
		logger.Warn("无法启用对时端口权限", "event", "ptp.capability.unavailable", "error", err)
	}
	var seed [8]byte
	rand.Read(seed[:])
	seed[0] = seed[0]&0xfc | 2
	id := be.Uint64(seed[:])
	c := &Clock{status: Status{ClockID: id, Reason: "starting"}}
	go c.run(ctx, id, logger)
	return c
}

func (c *Clock) run(ctx context.Context, id uint64, logger *slog.Logger) {
	lastReason := ""
	for ctx.Err() == nil {
		w, err := openWire(id)
		if err == nil {
			logger.Info("PTP 时钟端口已就绪", "event", "ptp.ready", "interfaces", len(w.links), "clock_id", id)
			lastReason = ""
			e := engine{wire: w, local: id, peers: make(map[netip.Addr]*peerClock)}
			err = e.serve(ctx, c, logger)
		}
		if ctx.Err() != nil {
			return
		}
		if errors.Is(err, errLinksChanged) {
			c.publish(Status{ClockID: id, Reason: "network_unavailable"}, nil)
			logger.Info("网卡变化，重开 PTP 时钟端口", "event", "ptp.interfaces.changed", "module", "ptp")
			continue
		}
		reason := unavailableReason(err)
		c.publish(Status{ClockID: id, Reason: reason}, nil)
		if reason != lastReason {
			logger.Warn("PTP 时钟暂不可用", "event", "ptp.unavailable", "reason", reason, "error", err)
			lastReason = reason
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(3 * time.Second):
		}
	}
}

func unavailableReason(err error) string {
	switch {
	case errors.Is(err, syscall.EADDRINUSE):
		return "port_in_use"
	case errors.Is(err, syscall.EACCES):
		return "permission_denied"
	default:
		return "network_unavailable"
	}
}
