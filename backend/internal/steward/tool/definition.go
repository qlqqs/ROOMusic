// Package tool 定义管家工具合同、启动时注册表与逐次鉴权的调用入口。
package tool

import (
	"context"
	"encoding/json"

	"github.com/qlqq/roomusic/backend/internal/identity"
	"github.com/qlqq/roomusic/backend/internal/platform/i18n"
)

// Role 是工具要求的最低身份。
type Role string

const (
	// RoleMember 允许成员和管理员；成员在 identity 中的角色值是 user。
	RoleMember Role = "user"
	// RoleAdmin 只允许管理员。
	RoleAdmin Role = "admin"
)

// Allows 判断当前已认证用户是否满足最低身份，不保存此前调用的鉴权结果。
func (role Role) Allows(user identity.User) bool {
	switch role {
	case RoleMember:
		return user.Role == "user" || user.Role == "admin"
	case RoleAdmin:
		return user.Role == "admin"
	default:
		return false
	}
}

// Scope 表示工具的影响范围。
type Scope string

const (
	// ScopeRead 表示只读工具。
	ScopeRead Scope = "read"
	// ScopePersonal 表示只影响调用者自己的工具。
	ScopePersonal Scope = "personal"
	// ScopeShared 表示影响共享曲库或配置的工具。
	ScopeShared Scope = "shared"
)

// SourceChat 表示由聊天入口发起调用。
const SourceChat = "chat"

// SourceCuration 表示由自动整理后台运行发起调用。
const SourceCuration = "curation"

// SourceDiagnosis 表示后台错误调查。
const SourceDiagnosis = "diagnosis"

// SourceMCP 表示由 MCP 入口发起调用。
const SourceMCP = "mcp"

// Caller 携带入口提供的当前已认证用户与调用来源。
// 入口负责取得当前用户，工具处理器仍须按 User 限定具体资源的可见范围。
type Caller struct {
	CanViewImages bool `json:"-"`
	attachments   *[]Attachment

	UserValues     map[string]string `json:"-"`
	ReviewID       string
	ReviewDecision string
	// 以下字段只由已认证的后端入口与运行时设置，不从工具参数读取。
	ReviewPreview   bool `json:"-"` // 仅独立审查重读预览时设置。
	SharedExecution bool
	ConversationID  string
	PlanID          string
	Mode            string
	TokenID         string
	IdempotencyKey  string
	RequestID       string

	// User 是本次调用的当前用户。
	User identity.User
	// Source 是发起调用的入口。
	Source string
}

// Handler 执行已经通过身份、范围和输入校验的工具，沿用调用方的取消上下文。
// 返回值必须是合法 JSON，且由业务工具移除 ADR 0005 禁止发给模型的字段。
type Handler func(ctx context.Context, caller Caller, input json.RawMessage) (json.RawMessage, error)

type Previewer func(context.Context, Caller, json.RawMessage) (Preview, error)

// Change 是确认卡片中的字段变化。
type Change struct {
	Field  string `json:"field"`
	Before any    `json:"before"`
	After  any    `json:"after"`
}

// Param 是已经格式化的方案参数。
type Param struct {
	Label string `json:"label"`
	Value string `json:"value"`
}

// UserField 在确认卡填写，值只存在于确认请求的内存中。
type UserField struct {
	Name     string `json:"name"`
	Label    string `json:"label"`
	LabelEn  string `json:"-"`
	Secret   bool   `json:"secret"`
	Optional bool   `json:"optional,omitempty"`
	// EmptyAsNull 对只写密钥保留 HTTP 接口的显式清除语义。
	EmptyAsNull bool `json:"-"`
}

func (f UserField) in(locale i18n.Locale) UserField {
	f.Label = i18n.T(f.Label, f.LabelEn).In(locale)
	f.LabelEn = ""
	return f
}

// Preview 是只读计算的展示快照，执行器仍负责最终校验。
type Preview struct {
	Icon       string      `json:"icon,omitempty"`
	Params     []Param     `json:"params,omitempty"`
	Statement  string      `json:"statement,omitempty"`
	Outcome    *Outcome    `json:"outcome,omitempty"`
	Label      string      `json:"label,omitempty"`
	Sensitive  bool        `json:"sensitive,omitempty"`
	UserFields []UserField `json:"user_fields,omitempty"`

	// 后台核对结果仅由后端预览生成，写入前仍须复核。
	BackgroundDirect bool            `json:"-"`
	Contradicted     bool            `json:"-"`
	Verification     json.RawMessage `json:"verification,omitempty"`
	Target           string          `json:"target"`
	Changes          []Change        `json:"changes"`
	Summary          string          `json:"summary"`
}

// Basis 只说明模型提供的依据，不授予执行权限。
type Basis struct {
	Source string `json:"source"`
	Note   string `json:"note"`
}

// Definition 是业务包提供并由 app 注册的工具合同。
// 两个 schema 都仅支持 type、properties、required、additionalProperties: false、
// description、anyOf、enum、items、minimum、maximum、minLength、maxLength、minItems、maxItems；不支持的关键字在注册时拒绝。
type Definition struct {
	Deferred   bool
	LabelEn    string      `json:"-"`
	Label      string      `json:"label,omitempty"`
	Sensitive  bool        `json:"sensitive,omitempty"`
	UserFields []UserField `json:"user_fields,omitempty"`

	// HideRoleDenied 使身份不足的调用与读取目标不存在返回同一错误。
	HideRoleDenied bool
	// MaxOutputBytes 为需要返回全文的只读工具预留 JSON 编码空间；零值沿用通用上限。
	MaxOutputBytes int
	// ExcludeFromMCP 将实例内接口入口留给管家对话与获准的后台调查。
	ExcludeFromMCP bool
	// ReadOnly 允许 personal 范围的只读工具供只读 MCP 令牌使用。
	ReadOnly bool
	// InvalidInputCode 为空时沿用 validation_failed。
	InvalidInputCode ErrorCode
	// Available 按当前调用者设置决定是否可见和可调用；nil 表示始终可用。
	Available func(context.Context, Caller) bool

	Preview Previewer

	// Name 是唯一工具名。
	Name string
	// Description 是展示给模型和客户端的说明。
	Description string
	// Input 是输入的 JSON Schema 对象。
	Input json.RawMessage
	// Output 是输出的 JSON Schema 对象；处理器负责满足此合同。
	Output json.RawMessage
	// MinRole 是最低身份。
	MinRole Role
	// Scope 是影响范围。
	Scope Scope
	// Revertible 表示操作是否可撤销。
	Revertible bool
	// Untrusted 表示输出是否含标签、歌词、文件名等不可信文本。
	Untrusted bool
	// Handler 是经调用入口校验后执行的处理器。
	Handler Handler
}

func (d Definition) checkUserFields(value any) error {
	args, _ := value.(map[string]any)
	for _, field := range d.UserFields {
		if _, exists := args[field.Name]; exists {
			return &Error{Code: CodeInvalidInput, Tool: d.Name, Message: field.Name + " 由用户在方案卡填写"}
		}
	}
	return nil
}

// RoleDeniedError 为注册表与入口身份复查提供相同的拒绝结果。
func (d Definition) RoleDeniedError() *Error {
	if d.HideRoleDenied {
		return &Error{Code: CodeTargetNotFound, Tool: d.Name, Message: "目标不存在"}
	}
	return &Error{Code: CodePermissionDenied, Tool: d.Name, Message: "无权调用此工具"}
}

// Result 是一次成功调用的有界结果。
type Result struct {
	Attachments []Attachment `json:"-"`
	// Output 是完整 JSON；截断时改为承载原始 JSON 文本前缀的 JSON 字符串。
	// 截断结果不再符合工具声明的输出 schema，读取方必须同时检查 Truncated。
	Output json.RawMessage `json:"output"`
	// Truncated 表示输出是否因大小上限而截断。
	Truncated bool `json:"truncated"`
	// Untrusted 沿用工具声明；固定来源标记由运行时包装。
	Untrusted bool `json:"untrusted"`
}
