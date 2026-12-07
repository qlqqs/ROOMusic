package diagnostics

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"syscall"

	"golang.org/x/sys/unix"
)

var errDenied = errors.New("禁止读取该路径")
var reservedDeployDirs = []string{"secrets", "postgres", "data", "backups"}

const credentialKeyPattern = `(?i)password|passwd|secret|token|key|credential|authorization|cookie|dsn|database[_-]?url`

var secretKey = regexp.MustCompile(credentialKeyPattern)

// CredentialKey 识别日志、部署配置和接口响应中承载凭据的键。
func CredentialKey(name string) bool { return secretKey.MatchString(name) }

var assignment = regexp.MustCompile(`^([ \t]*(?:-[ \t]+)?(?:export[ \t]+)?["']?)([\w.-]+)(["']?[ \t]*[:=][ \t]*)(.*)$`)
var embeddedSecret = regexp.MustCompile(`[\w.-]*(?:` + credentialKeyPattern + `)[\w.-]*["']?\s*[:=]`)

const absolutePathStart = `(?:[A-Za-z]:[\\/]|/|\\\\)`

var (
	uriPattern        = regexp.MustCompile(`(?i)[a-z][a-z0-9+.-]*://[^\s<>"']+`)
	credentialPattern = regexp.MustCompile(`(?i)(?:\b(?:[a-z0-9_]*_)?(?:u|p|t|s|host|hostaddr|dbname|user|sslmode)["']?\s*[:=]|\b(?:authorization\s*:\s*)?(?:basic|token|bearer)\s+\S+|\bsk-(?:ant-)?[a-z0-9_-]+|[^\s/:@]+:[^\s/@]+@[^\s/]+)`)
	// 只在词首识别绝对路径；保留 MIME 与普通相对路径中的斜杠。空格属于路径直到分隔符。
	pathPattern        = regexp.MustCompile(`(^|[\s=:"'(\[（：])` + absolutePathStart + `[^\r\n<>"'|,;)]*`)
	routePattern       = regexp.MustCompile(`^(?:[A-Z]+ )?/api(?:/[a-zA-Z0-9_{}.-]+)*/?$|^(?:[A-Z]+ )?/(?:healthz|readyz|metrics)/?$|^/rest/$`)
	clientRoutePattern = regexp.MustCompile(`^/$|^(/(\$[A-Za-z][A-Za-z0-9]*|\$|[a-z]+(-[a-z]+)*))+/?$`)

	// privateKeyBlock 匹配 PEM 私钥块，含缺少结尾标记的块。
	privateKeyBlock = regexp.MustCompile(`(?s)-----BEGIN [A-Z ]*PRIVATE KEY-----.*?(?:-----END [A-Z ]*PRIVATE KEY-----|$)`)
	// publicToken 匹配无键名的常见 GitHub、AWS 和 Slack 访问令牌。
	publicToken = regexp.MustCompile(`(?i)\b(?:gh[pousr]_[a-z0-9_]{16,}|github_pat_[a-z0-9_]{16,}|AKIA[A-Z0-9]{16}|xox[baprs]-[a-z0-9-]{10,})\b`)
)

type fileAccess struct {
	roots                               []string
	denied                              []string
	instanceKey, deployRoot, backupRoot string
}

type diagnosticFile struct {
	*os.File
	info         fs.FileInfo
	metadataOnly bool
}

func absolutePath(path string) string {
	if path == "" {
		return ""
	}
	value, err := filepath.Abs(path)
	if err != nil {
		return ""
	}
	return value
}

func resolvedPath(path string) string {
	if path == "" {
		return ""
	}
	if real, err := filepath.EvalSymlinks(path); err == nil {
		return absolutePath(real)
	}
	return absolutePath(path)
}

func (s *Service) fileAccess() fileAccess {
	policy := fileAccess{deployRoot: resolvedPath(s.DeployDirectory), backupRoot: resolvedPath(s.BackupDirectory)}
	for _, root := range []string{s.DataDirectory, s.DeployDirectory} {
		if abs := absolutePath(root); abs != "" {
			policy.roots = append(policy.roots, abs)
		}
	}
	if s.InstanceKeyPath != "" {
		policy.instanceKey = s.InstanceKeyPath
		policy.denied = append(policy.denied, policy.instanceKey)
	}
	if s.DeployDirectory != "" {
		for _, name := range reservedDeployDirs {
			policy.denied = append(policy.denied, filepath.Join(s.DeployDirectory, name))
		}
	}
	for _, path := range append([]string(nil), policy.denied...) {
		policy.denied = append(policy.denied, resolvedPath(path))
	}
	return policy
}

func inDirectory(path, root string) bool {
	if root == "" {
		return false
	}
	relative, err := filepath.Rel(root, path)
	return err == nil && filepath.IsLocal(relative)
}

func (p fileAccess) forbidden(path string) bool {
	for _, dir := range p.denied {
		if inDirectory(path, absolutePath(dir)) {
			return true
		}
	}
	return false
}

func (p fileAccess) open(path string) (*diagnosticFile, error) {
	if !filepath.IsAbs(path) || filepath.Clean(path) != path {
		return nil, errors.New("path 必须是规范化绝对路径")
	}
	if p.forbidden(path) {
		return nil, errDenied
	}
	for _, directory := range p.roots {
		if !inDirectory(path, directory) {
			continue
		}
		root, err := os.OpenRoot(directory)
		if err != nil {
			return nil, errors.New("无法打开诊断目录")
		}
		defer root.Close()
		relative, err := filepath.Rel(directory, path)
		if err != nil {
			return nil, errDenied
		}
		file, err := root.OpenFile(relative, os.O_RDONLY|unix.O_NONBLOCK, 0)
		if err != nil {
			return nil, errors.New("无法打开区域内的指定路径")
		}
		opened, err := p.inspect(file)
		if err != nil {
			file.Close()
		}
		return opened, err
	}
	return nil, errDenied
}

func (p fileAccess) inspect(file *os.File) (*diagnosticFile, error) {
	// Root 限制软链接解析范围，再用已打开的描述符检查真实位置及密钥硬链接。
	actual, err := os.Readlink("/proc/self/fd/" + strconv.FormatUint(uint64(file.Fd()), 10))
	if err != nil || p.forbidden(actual) {
		return nil, errDenied
	}
	info, err := file.Stat()
	if err != nil || !(info.IsDir() || info.Mode().IsRegular()) {
		return nil, errors.New("目标必须是普通文件或目录")
	}
	if stat, ok := info.Sys().(*syscall.Stat_t); ok && info.Mode().IsRegular() && stat.Nlink > 1 {
		if inDirectory(actual, p.deployRoot) {
			return nil, errDenied
		}
		if p.instanceKey != "" {
			key, err := os.Stat(p.instanceKey)
			if err != nil && !os.IsNotExist(err) || err == nil && os.SameFile(info, key) {
				return nil, errDenied
			}
		}
	}
	return &diagnosticFile{File: file, info: info, metadataOnly: inDirectory(actual, p.backupRoot)}, nil
}
