package config

import "os"

const (
	InstallFnos      = "fnos"
	InstallContainer = "container"
	InstallOther     = "other"

	DatabaseEmbedded = "embedded"
	DatabaseExternal = "external"
)

// InstallMethod 根据启动环境判断当前实例的安装方式。
func InstallMethod() string {
	return detectInstall(os.Getenv, fileExists)
}

func detectInstall(getenv func(string) string, exists func(string) bool) string {
	// 此变量仅由飞牛包启动脚本 deploy/fnos/cmd/common 设置，library 的文件夹权限提示也读取它。
	if getenv("ROOMUSIC_BROWSE_ROOTS_FILE") != "" {
		return InstallFnos
	}
	if inContainer(exists) {
		return InstallContainer
	}
	return InstallOther
}

// InContainer 判断当前进程是否在容器内运行。
func InContainer() bool {
	return inContainer(fileExists)
}

func inContainer(exists func(string) bool) bool {
	return exists("/.dockerenv") || exists("/run/.containerenv")
}

func fileExists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

// DatabaseType 返回当前实例配置的数据库类型。
func DatabaseType() string {
	if UseEmbeddedPostgres() {
		return DatabaseEmbedded
	}
	return DatabaseExternal
}
