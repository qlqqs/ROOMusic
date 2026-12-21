package networkproxy

import (
	"bytes"
	"errors"
	"testing"
)

// 请求不带密码时，只有协议、主机、端口、用户名都没变才沿用已存密文；没有已存密码时不受限。
func TestStoredPasswordOnlyForSameTarget(t *testing.T) {
	port, otherPort := 8080, 8081
	stored := []byte("sealed-synthetic-password")
	old := Settings{Endpoint: Endpoint{Scheme: "http", Host: "proxy.example", Port: &port, Username: "fixture"}}
	same := old.Endpoint
	samePort := 8080
	same.Port = &samePort
	if got, err := storedPassword(old, stored, same); err != nil || !bytes.Equal(got, stored) {
		t.Fatalf("目标不变应沿用已存密码：%q %v", got, err)
	}
	for name, change := range map[string]func(*Endpoint){
		"scheme":    func(e *Endpoint) { e.Scheme = "socks5" },
		"host":      func(e *Endpoint) { e.Host = "attacker.example" },
		"host-case": func(e *Endpoint) { e.Host = "Proxy.example" },
		"port":      func(e *Endpoint) { e.Port = &otherPort },
		"port-nil":  func(e *Endpoint) { e.Port = nil },
		"username":  func(e *Endpoint) { e.Username = "other" },
	} {
		t.Run(name, func(t *testing.T) {
			next := old.Endpoint
			change(&next)
			if got, err := storedPassword(old, stored, next); !errors.Is(err, ErrPasswordRequired) || got != nil {
				t.Fatalf("%s 变化后不带密码应拒绝：%q %v", name, got, err)
			}
			if got, err := storedPassword(old, nil, next); err != nil || got != nil {
				t.Fatalf("没有已存密码时不应受限：%q %v", got, err)
			}
		})
	}
	unset := Settings{Endpoint: Endpoint{Scheme: "http"}}
	if got, err := storedPassword(unset, stored, Endpoint{Scheme: "http"}); err != nil || !bytes.Equal(got, stored) {
		t.Fatalf("端口都为空时应视为未变：%q %v", got, err)
	}
}
