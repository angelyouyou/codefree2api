// limiter.go 实现上游并发闸门（UC-CHAT-09）。
//
// 语义选择：**排队等待，不直接拒绝**。
//
// 直接 429 会让客户端把一个"暂时忙"误读成"配额用尽"，进而退避重试整条对话；
// 排队则只增加单次延迟。真正无解的情况（客户端已断开、请求已超时）由 ctx 结束，
// 此时写不写响应都没意义，因此不额外加队列超时参数。
//
// 闸门覆盖"从发起上游请求到读完响应体"的整个区间：
// 流式请求如果只算到"响应头返回"，并发上限会形同虚设——SSE 的长尾才是主要占用。

package api

import (
	"context"
	"net/http"
	"strconv"
	"sync/atomic"
)

// Limiter 是计数信号量式的并发闸门。
//
// nil 指针表示"不限制"，调用方无需判断是否装配。
type Limiter struct {
	// sem 是容量为上限的令牌通道。
	sem chan struct{}
	// active 是当前在途数（供 /healthz 暴露）。
	active atomic.Int64
}

// NewLimiter 创建闸门；n<=0 表示不限制并返回 nil。
func NewLimiter(n int) *Limiter {
	if n <= 0 {
		return nil
	}
	return &Limiter{sem: make(chan struct{}, n)}
}

// Capacity 返回上限；nil 表示不限制时返回 0。
func (l *Limiter) Capacity() int {
	if l == nil {
		return 0
	}
	return cap(l.sem)
}

// Active 返回当前在途数。
func (l *Limiter) Active() int {
	if l == nil {
		return 0
	}
	return int(l.active.Load())
}

// Acquire 取得一个并发名额，返回释放函数。
//
// 返回错误表示等待期间 ctx 结束（客户端断开或请求超时）：调用方不应再写响应体。
func (l *Limiter) Acquire(ctx context.Context) (func(), error) {
	if l == nil {
		return func() {}, nil
	}
	select {
	case l.sem <- struct{}{}:
		l.active.Add(1)
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	var released atomic.Bool
	return func() {
		// 防重复释放：控制器里 defer 与错误路径都可能触发。
		if released.Swap(true) {
			return
		}
		<-l.sem
		l.active.Add(-1)
	}, nil
}

// acquireFor 在 handler 入口取得名额；失败时写一个可操作的错误响应。
//
// 返回 nil 表示调用方应立即返回（已经写过响应）。
func (s *Server) acquireFor(w http.ResponseWriter, r *http.Request) (func(), bool) {
	release, err := s.opts.Limiter.Acquire(r.Context())
	if err != nil {
		// 客户端已断开时这里写不出去也无妨；超时场景下这是给客户端的建议。
		w.Header().Set("Retry-After", "1")
		s.writeError(w, http.StatusServiceUnavailable, "server_busy",
			"网关并发已满，请稍后重试（上限 "+strconv.Itoa(s.opts.Limiter.Capacity())+"）")
		return nil, false
	}
	return release, true
}
