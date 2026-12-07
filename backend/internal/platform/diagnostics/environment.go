package diagnostics

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"golang.org/x/sys/unix"
)

type mount struct {
	Point    string `json:"mount_point"`
	Root     string `json:"root"`
	Type     string `json:"filesystem_type"`
	Source   string `json:"source"`
	ReadOnly bool   `json:"read_only"`
}

func parseMountInfo(data string) []mount {
	unescape := strings.NewReplacer(`\040`, " ", `\011`, "\t", `\012`, "\n", `\134`, `\`)
	out := []mount{}
	for line := range strings.SplitSeq(data, "\n") {
		left, right, ok := strings.Cut(line, " - ")
		before, after := strings.Fields(left), strings.Fields(right)
		if !ok || len(before) < 6 || len(after) < 3 {
			continue
		}
		out = append(out, mount{Point: unescape.Replace(before[4]), Root: unescape.Replace(before[3]), Type: after[0], Source: unescape.Replace(after[1]), ReadOnly: slices.Contains(strings.Split(before[5], ","), "ro") || slices.Contains(strings.Split(after[2], ","), "ro")})
	}
	return out
}

// 名称顺序对应 Linux capability.h 的位编号。
var capabilities = strings.Fields("CHOWN DAC_OVERRIDE DAC_READ_SEARCH FOWNER FSETID KILL SETGID SETUID SETPCAP LINUX_IMMUTABLE NET_BIND_SERVICE NET_BROADCAST NET_ADMIN NET_RAW IPC_LOCK IPC_OWNER SYS_MODULE SYS_RAWIO SYS_CHROOT SYS_PTRACE SYS_PACCT SYS_ADMIN SYS_BOOT SYS_NICE SYS_RESOURCE SYS_TIME SYS_TTY_CONFIG MKNOD LEASE AUDIT_WRITE AUDIT_CONTROL SETFCAP MAC_OVERRIDE MAC_ADMIN SYSLOG WAKE_ALARM BLOCK_SUSPEND AUDIT_READ PERFMON BPF CHECKPOINT_RESTORE")

func processIdentity(data string) map[string]any {
	out := map[string]any{}
	for line := range strings.SplitSeq(data, "\n") {
		key, value, _ := strings.Cut(line, ":")
		switch key {
		case "Uid", "Gid", "Groups":
			ids := []uint64{}
			for _, id := range strings.Fields(value) {
				if n, err := strconv.ParseUint(id, 10, 32); err == nil {
					ids = append(ids, n)
				}
			}
			out[strings.ToLower(key)] = ids
		case "CapEff":
			mask, _ := strconv.ParseUint(strings.TrimSpace(value), 16, 64)
			names := []string{}
			for i, name := range capabilities {
				if mask&(1<<i) != 0 {
					names = append(names, "CAP_"+name)
				}
			}
			out["cap_eff"] = names
		}
	}
	return out
}

func RuntimeEnvironment(ctx context.Context, paths []string) (any, error) {
	env := map[string]string{}
	for _, entry := range os.Environ() {
		name, value, _ := strings.Cut(entry, "=")
		if strings.HasPrefix(name, "ROOMUSIC_") || name == "TZ" || name == "PUID" || name == "PGID" {
			env[name] = RedactSetting(name, value)
		}
	}
	mounts, err := os.ReadFile("/proc/self/mountinfo")
	if err != nil {
		return nil, errors.New("无法读取挂载信息")
	}
	status, err := os.ReadFile("/proc/self/status")
	if err != nil {
		return nil, errors.New("无法读取进程身份")
	}
	access := []map[string]any{}
	for _, path := range paths {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if !filepath.IsAbs(path) {
			return nil, errors.New("权限检查需要绝对路径")
		}
		access = append(access, map[string]any{"path": path, "exists": unix.Access(path, unix.F_OK) == nil, "readable": unix.Access(path, unix.R_OK) == nil, "writable": unix.Access(path, unix.W_OK) == nil, "executable": unix.Access(path, unix.X_OK) == nil})
	}
	return map[string]any{"environment": env, "mounts": parseMountInfo(string(mounts)), "identity": processIdentity(string(status)), "paths": access}, nil
}
