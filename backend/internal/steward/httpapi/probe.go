package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"time"

	"github.com/qlqq/roomusic/backend/internal/identity"
	"github.com/qlqq/roomusic/backend/internal/platform/httpserver"
	"github.com/qlqq/roomusic/backend/internal/platform/i18n"
	"github.com/qlqq/roomusic/backend/internal/steward/provider"
	"github.com/qlqq/roomusic/backend/internal/steward/runtime"
)

type probeInput struct {
	// Endpoint 是用户填写的 HTTP(S) 基础地址。
	Endpoint *string `json:"endpoint"`
	// Key 是只写密钥，省略保留，显式 null 清除。
	Key json.RawMessage `json:"key"`
	// Model 是用于探测的对话模型。
	Model *string `json:"model"`
}

// maxConcurrentProbes 是全实例同时进行的连接测试上限。
const maxConcurrentProbes = 2

// probe 先读设置，在事务外发网络请求，成功后用短事务写入结果；失败的探测不保存设置。
func (h *Handlers) probe(w http.ResponseWriter, r *http.Request, user identity.User) {
	var input probeInput
	if !decodeInput(w, r, &input) {
		return
	}
	patch := settingsInput{Endpoint: input.Endpoint, Key: input.Key, Model: input.Model}
	if !validSettingsInput(&patch) {
		invalidInput(w, r)
		return
	}
	result := provider.ProbeResult{Vision: provider.VisionUnknown, Models: []provider.Model{}, ToolSupport: provider.ToolSupportUnconfirmed, NativeSearch: provider.NativeSearchUnknown}
	probedAt := time.Now().UTC()
	current, err := h.store.GetUserSettings(r.Context(), user.ID)
	var failure *problem
	if err == nil {
		failure, err = h.runProbe(r.Context(), user, current, patch, &result, &probedAt)
	}
	if failure != nil {
		httpserver.WriteJSON(w, failure.status, struct {
			httpserver.APIError
			// ProbeResult 是本次失败的探测报告，未保存到设置。
			ProbeResult provider.ProbeResult `json:"probe_result"`
			// ProbedAt 是本次探测时间。
			ProbedAt time.Time `json:"probed_at"`
		}{httpserver.APIError{Error: httpserver.APIErrorDetail{Code: failure.code, Message: failure.message.In(i18n.FromContext(r.Context()))}, RequestID: w.Header().Get("X-Request-ID")}, result, probedAt})
		return
	}
	if err != nil {
		h.writeSettingsError(w, r, err)
		return
	}
	raw, err := json.Marshal(result)
	if err != nil {
		h.writeSettingsError(w, r, err)
		return
	}
	cancelRuns := false
	saved, err := h.store.UpdateUserSettings(r.Context(), user.ID, func(latest runtime.UserSettings) (runtime.UserSettingsInput, error) {
		update, err := h.mergeSettings(user.ID, latest, patch)
		if err != nil {
			return update, err
		}
		cancelRuns = modelSettingsChanged(latest, update)
		// 探测期间他处改了端点、协议、模型或密钥时，结果不再对应当前设置，只保存本次提交的字段。
		if sameProbeTarget(current, latest) {
			update.Probe = &runtime.ProbeResult{Result: raw, ProbedAt: probedAt}
			update.Overrides = json.RawMessage(`{}`)
			update.Protocol = string(result.Protocol)
		}
		return update, nil
	})
	if err != nil {
		h.writeSettingsError(w, r, err)
		return
	}
	h.writeUpdatedSettings(w, r, user, saved, cancelRuns)
}

// runProbe 按合并后的设置测试端点，不开事务。返回的 problem 连同探测报告一起回给客户端。
func (h *Handlers) runProbe(ctx context.Context, user identity.User, current runtime.UserSettings, patch settingsInput, result *provider.ProbeResult, probedAt *time.Time) (*problem, error) {
	update, err := h.mergeSettings(user.ID, current, patch)
	if err != nil {
		return nil, err
	}
	if update.Endpoint == "" {
		return &notConfiguredProblem, nil
	}
	key, clearKey, err := parseKey(patch.Key)
	if err != nil {
		return nil, err
	}
	var plaintext string
	if key != nil {
		plaintext = *key
	} else if !clearKey && !update.ClearKey && current.Key != nil {
		decoded, err := h.secrets.Open(user.ID, modelKeyPurpose, current.Key.Ciphertext)
		if err != nil {
			return &notConfiguredProblem, nil
		}
		plaintext = string(decoded)
	}
	if err := h.probes.Acquire(ctx, 1); err != nil {
		return nil, err
	}
	defer h.probes.Release(1)
	client, err := h.outboundClient(ctx, user)
	if err != nil {
		return nil, err
	}
	defer client.CloseIdleConnections()
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	if err := preflight(ctx, client, update.Endpoint); err != nil {
		p := outboundProblem(err)
		kind := provider.ErrorUnreachable
		if p.code == "egress_denied" {
			kind = provider.ErrorEgressDenied
		}
		if p.code == "provider_timeout" {
			kind = provider.ErrorTimeout
		}
		result.Failures = []provider.ProbeFailure{{Step: "endpoint", Error: &provider.Error{Kind: kind, Message: p.message.In(i18n.FromContext(ctx))}}}
		return &p, nil
	}
	*result, err = provider.Probe(provider.WithStrictSchemaLogger(ctx, h.logger), client, update.Endpoint, plaintext, update.Model)
	*probedAt = time.Now().UTC()
	if err != nil {
		p := outboundProblem(err)
		return &p, nil
	}
	// 更早的协议尝试失败不影响最终成功；明确不支持工具是有效结论，其他工具步骤失败不保存。
	for _, step := range result.Failures {
		if step.Step == "tools" && step.Error.Kind != provider.ErrorToolUnsupported {
			p := providerProblem(step.Error.Kind)
			return &p, nil
		}
	}
	return nil, nil
}

func sameProbeTarget(a, b runtime.UserSettings) bool {
	keyA, keyB := []byte(nil), []byte(nil)
	if a.Key != nil {
		keyA = a.Key.Ciphertext
	}
	if b.Key != nil {
		keyB = b.Key.Ciphertext
	}
	return a.Endpoint == b.Endpoint && a.Protocol == b.Protocol && a.Model == b.Model && bytes.Equal(keyA, keyB)
}
