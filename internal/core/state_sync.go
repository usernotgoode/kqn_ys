package core

import (
	"context"
	"sync"
	"time"
)

// StateTracker 提供跨协程的内存状态序号与零延迟唤醒广播。
// 前端携带 since_seq 请求时：若当前序号已变更立即返回；否则最长挂起 1.5~2.0s，状态一变瞬间唤醒。
type StateTracker struct {
	mu     sync.Mutex
	seq    int64
	notify chan struct{}
}

func NewStateTracker() *StateTracker {
	return &StateTracker{
		seq:    1,
		notify: make(chan struct{}),
	}
}

func (t *StateTracker) Current() int64 {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.seq
}

func (t *StateTracker) Notify() int64 {
	t.mu.Lock()
	t.seq++
	seq := t.seq
	old := t.notify
	t.notify = make(chan struct{})
	close(old)
	t.mu.Unlock()
	return seq
}

func (t *StateTracker) Wait(ctx context.Context, sinceSeq *int64, timeout time.Duration) int64 {
	if timeout < 0 {
		timeout = 0
	}
	if timeout > 2*time.Second {
		timeout = 2 * time.Second
	}
	t.mu.Lock()
	cur := t.seq
	ch := t.notify
	t.mu.Unlock()

	if sinceSeq == nil || cur != *sinceSeq || timeout == 0 {
		return cur
	}

	timer := time.NewTimer(timeout)
	defer timer.Stop()

	select {
	case <-ch:
		return t.Current()
	case <-timer.C:
		return t.Current()
	case <-ctx.Done():
		return t.Current()
	}
}
