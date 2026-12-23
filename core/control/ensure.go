package control

import (
	"context"
	"time"
)

const (
	// DefaultEnsureStartTimeout 是自动拉起 daemon 后等待就绪的默认超时。
	DefaultEnsureStartTimeout = 5 * time.Second
	// DefaultEnsurePollInterval 是轮询 daemon 就绪状态的默认间隔。
	DefaultEnsurePollInterval = 50 * time.Millisecond
)

// EnsureOptions 控制 EnsureDaemon 自动拉起后台 daemon 的行为。
type EnsureOptions struct {
	// BinaryPath 是 daemon 可执行文件路径；为空时默认使用 os.Executable()。
	BinaryPath string
	// Args 是传递给可执行文件的参数；为空时默认使用 []string{"daemon"}。
	Args []string
	// StartTimeout 是等待 daemon 就绪的超时时间；<= 0 时默认使用 DefaultEnsureStartTimeout。
	StartTimeout time.Duration
	// PollInterval 是轮询探测间隔；<= 0 时默认使用 DefaultEnsurePollInterval。
	PollInterval time.Duration
	// StartFunc 是可选的启动钩子（主要用于单元测试 mock 拉起）；
	// 为 nil 时使用默认的后台脱离会话（Setsid: true）方式启动进程。
	StartFunc func(ctx context.Context, binary string, args []string) error
}
