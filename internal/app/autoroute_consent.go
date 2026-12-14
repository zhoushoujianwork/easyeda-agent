// autoroute_consent.go — 官方自动布线默认关闭，须用户本次明确要求。
//
// 开源板实测（ATmega328P、ESP32-C3）：拥挤小板上嘉立创自动布线多数失败，
// 每次空等 1–3 分钟，布出的线还挡住后续通道；全程 AI 走线（route solve /
// route-critical / fanout / 逐段走线 + GND 铺铜缝合）更快也能布通。所以 CLI
// 默认拒绝启动官方自动布线和导入自动布线结果，只有调用方带上用户的原话
// （--user-requested，或 payload 的 userRequested）才放行。跟进/取消已经在跑
// 的作业（status / cancel / --job）不受限。
package app

import (
	"fmt"
	"strings"
)

// autorouteConsentKey 是 typed payload 里携带用户原话的字段；发往连接器前剥掉。
const autorouteConsentKey = "userRequested"

// autorouteStartActions 是会启动官方自动布线或导入自动布线结果的动作。
var autorouteStartActions = map[string]bool{
	"pcb.route.auto":       true,
	"pcb.route.auto.start": true,
	"pcb.import_autoroute": true,
}

const autorouteConsentHelp = "官方自动布线默认关闭：布线由 AI 自己完成（pcb escape-plan/fanout 引出 → " +
	"pcb route-critical 布电源与差分 → 逐网 pcb route solve 写入 → 必要时 pcb track/via 逐段补线，" +
	"GND 用 pcb power-pour 铺铜加缝合孔）。只有用户在本次对话里明确要求用自动布线时，" +
	"才带上 --user-requested \"<用户原话>\"（apply/call 的 payload 用 \"userRequested\"）重试。"

// errAutorouteNotRequested 是缺少用户同意时的统一错误。
func errAutorouteNotRequested(what string) error {
	return fmt.Errorf("%s 被拒绝：%s", what, autorouteConsentHelp)
}

// requireAutorouteConsent 校验命令行 --user-requested。
func requireAutorouteConsent(what, userRequested string) error {
	if strings.TrimSpace(userRequested) == "" {
		return errAutorouteNotRequested(what)
	}
	return nil
}

// gateAutorouteAction 在动作出口检查自动布线同意：非自动布线动作原样返回；
// 自动布线启动/导入动作要求 payload 带非空 userRequested，并返回剥掉该字段的
// 副本（连接器不认识它）。
func gateAutorouteAction(action string, payload any) (any, error) {
	if !autorouteStartActions[action] {
		return payload, nil
	}
	m, ok := payload.(map[string]any)
	if !ok {
		return nil, errAutorouteNotRequested(action)
	}
	quote, _ := m[autorouteConsentKey].(string)
	if strings.TrimSpace(quote) == "" {
		return nil, errAutorouteNotRequested(action)
	}
	out := make(map[string]any, len(m))
	for k, v := range m {
		if k != autorouteConsentKey {
			out[k] = v
		}
	}
	return out, nil
}

// withAutorouteConsent 把用户原话放进 payload，交给 gateAutorouteAction 核对。
func withAutorouteConsent(payload map[string]any, userRequested string) map[string]any {
	out := make(map[string]any, len(payload)+1)
	for k, v := range payload {
		out[k] = v
	}
	out[autorouteConsentKey] = strings.TrimSpace(userRequested)
	return out
}
