package agent

import (
	"context"
	"errors"
	"time"
)

// DOMBridge 抽象 Go 智能体向浏览器端发送 DOM 工具指令并挂起等待回执的窄端口。
//
// 仅当 RunManager 鉴权通过且请求显式开启 dom_mode 时注入到 runCtx 中，
// 非 DOM 常规对话零感知、零挂载。
type DOMBridge interface {
	Mode() DOMAgentMode
	IsAdmin() bool
	AllowedActions() []string
	AutoTimeout() time.Duration
	ConfirmTimeout() time.Duration
	LatestSnapshot() *DOMSnapshot
	DispatchAndWait(ctx context.Context, payload DOMToolCallPayload, timeout time.Duration) (ClientToolResult, error)
}

type domBridgeKey struct{}

func withDOMBridge(ctx context.Context, bridge DOMBridge) context.Context {
	if bridge == nil {
		return ctx
	}
	return context.WithValue(ctx, domBridgeKey{}, bridge)
}

func domBridgeFrom(ctx context.Context) DOMBridge {
	if ctx == nil {
		return nil
	}
	if b, ok := ctx.Value(domBridgeKey{}).(DOMBridge); ok {
		return b
	}
	return nil
}

// runDOMBridge 把 RunManager 中的单次 activeRun 适配为 DOMBridge。
type runDOMBridge struct {
	active         *activeRun
	emit           Emitter
	autoTimeout    time.Duration
	confirmTimeout time.Duration
}

var _ DOMBridge = (*runDOMBridge)(nil)

func (b *runDOMBridge) Mode() DOMAgentMode {
	return b.active.domMode
}

func (b *runDOMBridge) IsAdmin() bool {
	return b.active.isAdmin
}

func (b *runDOMBridge) AllowedActions() []string {
	if b.active == nil {
		return nil
	}
	return append([]string(nil), b.active.domAllowedActions...)
}

func (b *runDOMBridge) AutoTimeout() time.Duration {
	if b.autoTimeout > 0 {
		return b.autoTimeout
	}
	return DefaultDOMAutoTimeout
}

func (b *runDOMBridge) ConfirmTimeout() time.Duration {
	if b.confirmTimeout > 0 {
		return b.confirmTimeout
	}
	return DefaultDOMConfirmTimeout
}

func (b *runDOMBridge) LatestSnapshot() *DOMSnapshot {
	return b.active.latestDOMSnapshot()
}

func (b *runDOMBridge) DispatchAndWait(
	ctx context.Context,
	payload DOMToolCallPayload,
	timeout time.Duration,
) (ClientToolResult, error) {
	if err := ctx.Err(); err != nil {
		return ClientToolResult{}, err
	}
	if timeout <= 0 {
		timeout = DefaultDOMAutoTimeout
	}

	ch, err := b.active.registerPendingTool(payload.CallID, payload.SnapshotID)
	if err != nil {
		return ClientToolResult{}, err
	}

	if err := b.emit.EmitEvent(ctx, EventDOMToolCall, payload); err != nil {
		b.active.unregisterPendingTool(payload.CallID)
		return ClientToolResult{}, err
	}

	timer := time.NewTimer(timeout)
	defer timer.Stop()

	select {
	case res, ok := <-ch:
		if !ok {
			if ctx.Err() != nil {
				return ClientToolResult{}, ctx.Err()
			}
			return ClientToolResult{
				CallID:  payload.CallID,
				OK:      false,
				Aborted: true,
				Message: "页面操作已中止",
			}, nil
		}
		return res, nil
	case <-timer.C:
		b.active.unregisterPendingTool(payload.CallID)
		return ClientToolResult{
			CallID:  payload.CallID,
			OK:      false,
			Message: "等待浏览器执行结果超时，已自动释放挂起状态",
		}, context.DeadlineExceeded
	case <-ctx.Done():
		b.active.unregisterPendingTool(payload.CallID)
		return ClientToolResult{}, ctx.Err()
	}
}

var errDOMRunClosed = errors.New("dom run closed")
