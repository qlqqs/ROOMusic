// Package config 解码并校验进程的环境变量配置。它读取环境变量与指定的凭据文件，不含业务默认策略。
package config

import (
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/qlqq/roomusic/backend/internal/platform/buildinfo"
	"github.com/qlqq/roomusic/backend/internal/platform/weborigin"
)

// OriginMode 是配置加载时确定的来源校验模式。
type OriginMode string

const (
	OriginModeLegacy    OriginMode = "legacy"     // 非生产且清单为空：保留旧行为。
	OriginModeAllowList OriginMode = "allow-list" // 清单非空。
	OriginModeSameHost  OriginMode = "same-host"  // 生产且清单为空。
)

// Server 是进程启动所需的配置。
type Server struct {
	Backup              Backup
	Address             string
	Environment         string
	DatabaseURL         string
	AllowedOrigins      []string
	OriginMode          OriginMode
	SecureCookies       bool
	DeployDirectory     string
	DataDirectory       string
	PublicURL           string
	LANURL              string
	UpstreamMockURL     string
	UpdateCheckDisabled bool
	InsightsDisabled    bool
	InsightsURL         string
	InsightsURLExplicit bool
	SourceURL           string
	// FFmpegPath 是 ffmpeg 可执行文件的绝对路径；空表示在 PATH 中查找。找不到或自检不过时渲染不可用，应用照常启动。
	FFmpegPath      string
	FPCalcPath      string
	AudioAnalysis   bool
	SonicAnalysis   bool
	EmbedPath       string
	ScanWorkers     int
	AnalysisWorkers int
}

// ReservedLibraryPaths 返回不能与曲库重叠的程序自用目录。
func (s Server) ReservedLibraryPaths() []string {
	return []string{s.DataDirectory, s.Backup.Directory, s.DeployDirectory}
}

// DataDirectory 单独定位实例数据，无需加载数据库凭据。
func DataDirectory() string {
	dataDirectory := strings.TrimSpace(os.Getenv("ROOMUSIC_DATA_DIR"))
	if dataDirectory == "" {
		dataDirectory = "./data"
	}
	return dataDirectory
}

// Load 从环境变量读取并校验配置；缺少必需项或生产环境不安全时返回错误。
func Load() (Server, error) {
	dataDirectory := DataDirectory()
	publicURL := strings.TrimSpace(os.Getenv("ROOMUSIC_PUBLIC_URL"))
	if publicURL != "" {
		parsed, err := url.Parse(publicURL)
		if err != nil || parsed.Scheme == "" || parsed.Host == "" || parsed.Path != "" || parsed.RawQuery != "" || parsed.Fragment != "" {
			return Server{}, fmt.Errorf("ROOMUSIC_PUBLIC_URL must be an absolute origin")
		}
	}
	lanURL, err := configuredLANURL()
	if err != nil {
		return Server{}, err
	}
	mockURL, err := configuredUpstreamMockURL()
	if err != nil {
		return Server{}, err
	}
	ffmpegPath := strings.TrimSpace(os.Getenv("ROOMUSIC_FFMPEG_PATH"))
	if ffmpegPath != "" && !filepath.IsAbs(ffmpegPath) {
		return Server{}, fmt.Errorf("ROOMUSIC_FFMPEG_PATH must be an absolute path")
	}
	fpcalcPath := strings.TrimSpace(os.Getenv("ROOMUSIC_FPCALC_PATH"))
	if fpcalcPath != "" && !filepath.IsAbs(fpcalcPath) {
		return Server{}, fmt.Errorf("ROOMUSIC_FPCALC_PATH must be an absolute path")
	}
	databaseURL, err := DatabaseURL()
	if err != nil {
		return Server{}, err
	}
	backup, err := LoadBackup()
	if err != nil {
		return Server{}, err
	}
	embedPath := strings.TrimSpace(os.Getenv("ROOMUSIC_EMBED_PATH"))
	if embedPath == "" {
		embedPath = "/usr/local/bin/roomusic-embed"
	}
	if !filepath.IsAbs(embedPath) {
		return Server{}, fmt.Errorf("ROOMUSIC_EMBED_PATH must be an absolute path")
	}
	sonicAnalysis, err := configuredAnalysis("ROOMUSIC_SONIC_ANALYSIS")
	if err != nil {
		return Server{}, err
	}
	audioAnalysis, err := configuredAnalysis("ROOMUSIC_AUDIO_ANALYSIS")
	if err != nil {
		return Server{}, err
	}
	scanWorkers, err := configuredScanWorkers()
	if err != nil {
		return Server{}, err
	}
	analysisWorkers, err := configuredAnalysisWorkers()
	if err != nil {
		return Server{}, err
	}
	config := Server{SonicAnalysis: sonicAnalysis, EmbedPath: embedPath, AnalysisWorkers: analysisWorkers, LANURL: lanURL, UpstreamMockURL: mockURL, ScanWorkers: scanWorkers, AudioAnalysis: audioAnalysis, Backup: backup, Address: HTTPAddress(), Environment: configuredEnvironment(), DatabaseURL: databaseURL, SecureCookies: os.Getenv("ROOMUSIC_SECURE_COOKIES") == "true", DataDirectory: dataDirectory, DeployDirectory: os.Getenv("ROOMUSIC_DEPLOY_DIR"), PublicURL: publicURL, FFmpegPath: ffmpegPath, FPCalcPath: fpcalcPath}
	if err := configureInsights(&config); err != nil {
		return Server{}, err
	}
	config.UpdateCheckDisabled, err = configuredDisabled("ROOMUSIC_UPDATE_CHECK_DISABLED")
	if err != nil {
		return Server{}, err
	}
	config.AllowedOrigins, err = configuredAllowedOrigins(publicURL)
	if err != nil {
		return Server{}, err
	}
	switch {
	case len(config.AllowedOrigins) > 0:
		config.OriginMode = OriginModeAllowList
	case config.Environment == "production":
		if strings.TrimSpace(os.Getenv("ROOMUSIC_SECURE_COOKIES")) != "" {
			return Server{}, fmt.Errorf("ROOMUSIC_SECURE_COOKIES is not used in production; the Secure flag follows each origin's scheme")
		}
		if publicURL != "" {
			return Server{}, fmt.Errorf("ROOMUSIC_PUBLIC_URL is not used in production; list origins in ROOMUSIC_ALLOWED_ORIGINS to restrict access")
		}
		config.OriginMode = OriginModeSameHost
	default:
		config.OriginMode = OriginModeLegacy
	}
	return config, nil
}

// configuredAllowedOrigins 规范化并按首次出现顺序去重；清单模式拒绝含糊的旧配置。
func configuredAllowedOrigins(publicURL string) ([]string, error) {
	var origins []string
	seen := make(map[string]bool)
	for _, item := range strings.Split(os.Getenv("ROOMUSIC_ALLOWED_ORIGINS"), ",") {
		item = strings.TrimSpace(item)
		if item == "" {
			continue
		}
		origin, err := weborigin.ParseConfigured(item)
		if err != nil {
			return nil, fmt.Errorf("ROOMUSIC_ALLOWED_ORIGINS item %q %w", item, err)
		}
		if !seen[origin] {
			origins = append(origins, origin)
			seen[origin] = true
		}
	}
	if len(origins) == 0 {
		return origins, nil
	}
	if strings.TrimSpace(os.Getenv("ROOMUSIC_SECURE_COOKIES")) != "" {
		return nil, fmt.Errorf("ROOMUSIC_SECURE_COOKIES cannot be combined with ROOMUSIC_ALLOWED_ORIGINS; the Secure flag follows each origin's scheme")
	}
	if publicURL != "" {
		origin, err := weborigin.ParseConfigured(publicURL)
		if err != nil || !seen[origin] {
			return nil, fmt.Errorf("ROOMUSIC_PUBLIC_URL must be one of ROOMUSIC_ALLOWED_ORIGINS")
		}
	}
	return origins, nil
}

func configuredLANURL() (string, error) {
	raw := strings.TrimSpace(os.Getenv("ROOMUSIC_LAN_URL"))
	if raw == "" {
		return "", nil
	}
	u, err := url.Parse(raw)
	if err == nil && u.Scheme == "http" && u.Port() != "" {
		if _, err := weborigin.ParseConfigured(raw); err == nil {
			return "http://" + u.Host, nil
		}
	}
	return "", fmt.Errorf("ROOMUSIC_LAN_URL 必须是带主机与端口的 HTTP 来源地址")
}

func configuredUpstreamMockURL() (string, error) {
	raw := strings.TrimSpace(os.Getenv("ROOMUSIC_UPSTREAM_MOCK_URL"))
	if raw == "" {
		return "", nil
	}
	u, err := url.Parse(raw)
	if err == nil && u.User == nil && !strings.ContainsAny(raw, "?#") {
		origin, err := weborigin.FromHost(u.Scheme, u.Host)
		if err == nil {
			return origin + strings.TrimRight(u.EscapedPath(), "/"), nil
		}
	}
	return "", fmt.Errorf("ROOMUSIC_UPSTREAM_MOCK_URL 必须是带主机的 HTTP(S) 基础地址，不能含凭据、查询参数或片段")
}

func configuredEnvironment() string {
	if environment := os.Getenv("ROOMUSIC_ENV"); environment != "" {
		return environment
	}
	return "development"
}

// HTTPAddress 只读取 HTTP 监听地址；服务在等待和迁移数据库之前就要用它监听。
func HTTPAddress() string {
	if address := os.Getenv("ROOMUSIC_HTTP_ADDR"); address != "" {
		return address
	}
	return ":8080"
}

// DatabaseURL 仅读取数据库配置，不要求服务启动配置。
func DatabaseURL() (string, error) {
	value := strings.TrimSpace(os.Getenv("ROOMUSIC_DATABASE_URL"))
	passwordFile := os.Getenv("ROOMUSIC_DB_PASSWORD_FILE")
	if value == "" {
		directory, err := embeddedSocketDirectory()
		if err != nil {
			return "", err
		}
		return embeddedDatabaseURL(directory, embeddedPasswordFile())
	}
	if passwordFile == "" {
		return value, nil
	}
	parsed, err := url.Parse(value)
	if err != nil || (parsed.Scheme != "postgres" && parsed.Scheme != "postgresql") || parsed.Host == "" || parsed.User == nil || parsed.User.Username() == "" {
		return "", fmt.Errorf("使用密码文件时 ROOMUSIC_DATABASE_URL 必须是包含用户名的 PostgreSQL URL")
	}
	if _, present := parsed.User.Password(); present || parsed.Query().Has("password") {
		return "", fmt.Errorf("数据库密码不能同时配置在 URL 和密码文件中")
	}
	return databasePasswordURL(parsed, passwordFile)
}

func (settings EmbeddedPostgres) DatabaseURL() (string, error) {
	return embeddedDatabaseURL(settings.SocketDirectory, settings.PasswordFile)
}

func embeddedDatabaseURL(directory, passwordFile string) (string, error) {
	// pgx 与 libpq 一样，不把查询串里的 + 当空格。
	host := strings.ReplaceAll(url.QueryEscape(directory), "+", "%20")
	return databasePasswordURL(&url.URL{
		Scheme: "postgres", User: url.User("roomusic"), Path: "/roomusic",
		RawQuery: "host=" + host + "&sslmode=disable",
	}, passwordFile)
}

func databasePasswordURL(parsed *url.URL, passwordFile string) (string, error) {
	content, err := os.ReadFile(passwordFile)
	if err != nil {
		return "", fmt.Errorf("无法读取 ROOMUSIC_DB_PASSWORD_FILE")
	}
	// 与 PostgreSQL 官方入口的文件读取一致，去除文件末尾的换行。
	password := strings.TrimRight(string(content), "\n")
	if password == "" || strings.ContainsAny(password, "\r\n\x00") {
		return "", fmt.Errorf("数据库密码文件必须包含非空的单行密码")
	}
	parsed.User = url.UserPassword(parsed.User.Username(), password)
	return parsed.String(), nil
}

// configuredAnalysis 解析后台分析开关；默认开启。
func configuredAnalysis(key string) (bool, error) {
	switch value := strings.TrimSpace(os.Getenv(key)); value {
	case "", "on":
		return true, nil
	case "off":
		return false, nil
	default:
		return false, fmt.Errorf("%s must be on or off", key)
	}
}

// configuredScanWorkers 解析扫描读盘并发度；未配置时使用四个工作者。
func configuredScanWorkers() (int, error) {
	return configuredWorkers("ROOMUSIC_SCAN_WORKERS", 4)
}

func configuredAnalysisWorkers() (int, error) {
	return configuredWorkers("ROOMUSIC_AUDIO_ANALYSIS_WORKERS", 1)
}

func configuredWorkers(key string, defaultWorkers int) (int, error) {
	value := strings.TrimSpace(os.Getenv(key))
	if value == "" {
		return defaultWorkers, nil
	}
	workers, err := strconv.Atoi(value)
	if err != nil || workers < 1 || workers > 16 {
		return 0, fmt.Errorf("%s must be an integer between 1 and 16", key)
	}
	return workers, nil
}

const DefaultInsightsURL = "https://roomusic.org/api/v1/heartbeat"
const DefaultSourceURL = buildinfo.ProjectURL

func configuredDisabled(key string) (bool, error) {
	raw := strings.TrimSpace(os.Getenv(key))
	if raw == "" {
		return false, nil
	}
	value, err := strconv.ParseBool(raw)
	if err != nil {
		return false, fmt.Errorf("%s 必须是布尔值", key)
	}
	return value, nil
}

func configureInsights(s *Server) error {
	var err error
	s.InsightsDisabled, err = configuredDisabled("ROOMUSIC_INSIGHTS_DISABLED")
	if err != nil {
		return err
	}
	s.InsightsURL, err = configuredHTTPURL("ROOMUSIC_INSIGHTS_URL", DefaultInsightsURL)
	if err != nil {
		return err
	}
	s.InsightsURLExplicit = strings.TrimSpace(os.Getenv("ROOMUSIC_INSIGHTS_URL")) != ""
	s.SourceURL, err = configuredHTTPURL("ROOMUSIC_SOURCE_URL", DefaultSourceURL)
	return err
}

func configuredHTTPURL(key, fallback string) (string, error) {
	raw := strings.TrimSpace(os.Getenv(key))
	if raw == "" {
		return fallback, nil
	}
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" || u.User != nil {
		return "", fmt.Errorf("%s 必须是带主机且无凭据的 HTTP(S) 地址", key)
	}
	return raw, nil
}
