package sources

import (
	"context"
	"errors"
	"io"
	"net"
	"syscall"
)

// ErrTemporaryNetwork 表示这次只读查询可稍后补查，不能用来判断来源有没有对应版本。
var ErrTemporaryNetwork = errors.New("temporary_network_failure")

type musicReadKey struct{}

// WithMusicReadRetry 让管家聊天使用短重试，并保留后台补查需要的临时故障分类。
func WithMusicReadRetry(ctx context.Context) context.Context {
	return context.WithValue(ctx, musicReadKey{}, true)
}

// 只记录固定类别。请求地址、搜索词和网络错误原文不会进入来源日志。
func networkFailure(err error, sent, readingBody bool) (string, bool) {
	var dns *net.DNSError
	var transport net.Error
	switch {
	case errors.Is(err, context.Canceled):
		return "cancelled", false
	case errors.As(err, &dns):
		return "dns_failed", dns.IsTimeout || dns.IsTemporary
	case errors.As(err, &transport) && transport.Timeout():
		if readingBody {
			return "response_body_timeout", true
		}
		if sent {
			return "response_header_timeout", true
		}
		return "request_timeout", true
	case errors.Is(err, syscall.ECONNRESET):
		return "connection_reset", true
	case errors.Is(err, io.EOF), errors.Is(err, io.ErrUnexpectedEOF), errors.Is(err, net.ErrClosed), errors.Is(err, syscall.EPIPE):
		return "connection_closed", true
	case errors.Is(err, syscall.ECONNREFUSED), errors.Is(err, syscall.EHOSTUNREACH), errors.Is(err, syscall.ENETUNREACH):
		return "connect_failed", true
	default:
		return "request_failed", false
	}
}
