// logging.go 提供结构化日志：单行 JSON、按大小轮转、敏感字段脱敏。
//
// 为什么不用第三方库：本项目要求 CGO_ENABLED=0 且零运行时依赖（§11.1），
// 日志需求又很窄（单进程、单文件、按大小切），自研 200 行比引入 zap/logrus 更省心，
// 也避免"日志库自身打日志"这类排查噩梦。
//
// 三条硬约束（SR-012-01、§16.2、§9.3）：
//  1. 绝不输出 token / secret / 授权头——由 redact 在写盘前统一拦截；
//  2. 绝不输出提示词正文——调用方不得把 messages 内容塞进 kv（本包不校验，靠约定+评审）；
//  3. 单行一条记录，便于 grep 与后续采集。

package logging

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// Level 是日志级别，数值越大越严重。
//
// levelUnset 占 0 值是有意为之：Options.Level 不写时默认就是 info，
// 而不是"零值 = debug"，避免默认把调试日志写满磁盘。
type Level int

// 级别定义：Debug 仅排障时开启，Info 是默认值。
const (
	// levelUnset 是零值，构造时等价于 LevelInfo。
	levelUnset Level = iota
	// LevelDebug 输出最详细的记录（含上游耗时细项）。
	LevelDebug
	// LevelInfo 是默认级别，记录启动、请求摘要、状态变更。
	LevelInfo
	// LevelWarn 记录"功能正常但需要人注意"的情况（如配置回退、4xx）。
	LevelWarn
	// LevelError 记录失败（5xx、上游不可达、数据库异常）。
	LevelError

	// 轮转默认值：单文件 10 MiB、保留 5 个历史文件，合计上限约 60 MiB。
	defaultMaxBytes   = 10 << 20
	defaultMaxBackups = 5
	// maxValueLen 限制单个字段值的长度，避免把整段响应体写进日志。
	maxValueLen = 1024
)

// ParseLevel 把字符串解析为级别；空串视为 info。
func ParseLevel(s string) (Level, error) {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "", "info":
		return LevelInfo, nil
	case "debug":
		return LevelDebug, nil
	case "warn", "warning":
		return LevelWarn, nil
	case "error":
		return LevelError, nil
	}
	return LevelInfo, fmt.Errorf("未知日志级别 %q（可选 debug|info|warn|error）", s)
}

// String 返回级别的小写名，用于 JSON 的 level 字段。
func (l Level) String() string {
	switch l {
	case LevelDebug:
		return "debug"
	case LevelWarn:
		return "warn"
	case LevelError:
		return "error"
	default:
		return "info"
	}
}

// Options 是 New 的入参；Path 与 Writer 二选一（Path 优先）。
type Options struct {
	// Path 是日志文件路径；为空时写向 Writer。
	Path string
	// Writer 是 Path 为空时的输出目标（测试注入 bytes.Buffer 用）。
	Writer io.Writer
	// Level 是最低输出级别；零值为 LevelDebug，故调用方通常显式给 LevelInfo。
	Level Level
	// MaxBytes 是单文件大小上限（字节）；<=0 用默认 10 MiB。
	MaxBytes int64
	// MaxBackups 是保留的历史文件个数；<0 表示不轮转，0 用默认 5。
	MaxBackups int
	// Now 是可注入时钟，便于测试断言 ts 字段。
	Now func() time.Time
}

// Logger 是并发安全的 JSON 行日志器。
//
// 互斥锁覆盖"编码+写盘"整段，保证多 goroutine 下不会写出半行 JSON
// （SSE 并发连接场景下这点很关键）。
type Logger struct {
	mu     sync.Mutex
	out    io.Writer
	closer io.Closer
	level  Level
	now    func() time.Time
	// err 缓存首次写盘错误：日志写失败不应反过来打爆业务逻辑，但也不能静默。
	err error
}

// New 按 Options 构造日志器；Path 非空时会创建文件（0600）并按大小轮转。
func New(opts Options) (*Logger, error) {
	level := opts.Level
	if level == levelUnset {
		level = LevelInfo // 零值即默认级别，见 Level 的说明
	}
	if level < LevelDebug || level > LevelError {
		return nil, fmt.Errorf("logging: 非法级别 %d", int(opts.Level))
	}
	l := &Logger{out: opts.Writer, level: level, now: opts.Now}
	if l.now == nil {
		l.now = time.Now
	}
	if opts.Path != "" {
		rf, err := openRotatingFile(opts.Path, opts.MaxBytes, opts.MaxBackups)
		if err != nil {
			return nil, err
		}
		l.out = rf
		l.closer = rf
	}
	if l.out == nil {
		return nil, errors.New("logging: Path 与 Writer 至少要给一个")
	}
	return l, nil
}

// Close 刷新并关闭底层文件；同时返回首次写盘错误，便于 main 决定退出码。
//
// 关闭后 l.out 置 nil，后续 log 调用静默丢弃——这样"正在退出的进程里还有请求在打日志"
// 不会 panic，也不会往已关闭的 fd 上写。
func (l *Logger) Close() error {
	l.mu.Lock()
	defer l.mu.Unlock()
	var cerr error
	if l.closer != nil {
		cerr = l.closer.Close()
		l.closer = nil
	}
	l.out = nil
	return errors.Join(l.err, cerr)
}

// Err 返回首次写盘错误（没有则 nil）。
func (l *Logger) Err() error {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.err
}

// Enabled 判断某级别是否会输出，避免调用方先拼接昂贵字段再被丢弃。
func (l *Logger) Enabled(lv Level) bool { return lv >= l.level }

// Level 返回当前最低级别。
func (l *Logger) Level() Level { return l.level }

// Debug 输出 debug 级记录。
func (l *Logger) Debug(msg string, kv ...any) { l.log(LevelDebug, msg, kv) }

// Info 输出 info 级记录。
func (l *Logger) Info(msg string, kv ...any) { l.log(LevelInfo, msg, kv) }

// Warn 输出 warn 级记录。
func (l *Logger) Warn(msg string, kv ...any) { l.log(LevelWarn, msg, kv) }

// Error 输出 error 级记录。
func (l *Logger) Error(msg string, kv ...any) { l.log(LevelError, msg, kv) }

// log 是唯一写入口：编码、脱敏、截断、加锁写盘都在这里。
func (l *Logger) log(lv Level, msg string, kv []any) {
	if !l.Enabled(lv) {
		return
	}
	line := l.encode(lv, msg, kv)

	l.mu.Lock()
	defer l.mu.Unlock()
	if l.out == nil {
		return // 已 Close：丢弃而不是 panic，保证关闭期间的请求不会崩
	}
	if _, err := l.out.Write(line); err != nil && l.err == nil {
		l.err = err
	}
}

// encode 把一条记录编成"ts/level/msg + 调用方 kv"的单行 JSON。
//
// 手写编码而不是 map+Marshal：字段顺序稳定（ts、level、msg 永远在最前），
// 日志肉眼可读、diff 也稳定；kv 的值仍交给 encoding/json 保证类型正确。
func (l *Logger) encode(lv Level, msg string, kv []any) []byte {
	var b strings.Builder
	b.Grow(160)
	b.WriteString(`{"ts":`)
	b.WriteString(quote(l.now().UTC().Format(time.RFC3339Nano)))
	b.WriteString(`,"level":`)
	b.WriteString(quote(lv.String()))
	b.WriteString(`,"msg":`)
	b.WriteString(quote(truncate(msg)))

	for i := 0; i < len(kv); i += 2 {
		key, ok := kv[i].(string)
		if !ok {
			key = fmt.Sprintf("kv_%d", i/2)
		}
		if key == "" {
			key = fmt.Sprintf("kv_%d", i/2)
		}
		if i+1 >= len(kv) {
			// 奇数个参数是调用方写错：显式记下来，而不是静默丢掉。
			b.WriteString(`,"log_args_odd":`)
			b.WriteString(quote(key))
			break
		}
		b.WriteString(",")
		b.WriteString(quote(key))
		b.WriteString(":")
		b.WriteString(encodeValue(key, kv[i+1]))
	}
	b.WriteString("}\n")
	return []byte(b.String())
}

// encodeValue 编码单个值：敏感键一律写 "***"，字符串过长则截断。
func encodeValue(key string, v any) string {
	if sensitiveKey(key) {
		return `"***"`
	}
	if s, ok := v.(string); ok {
		return quote(truncate(s))
	}
	if err, ok := v.(error); ok {
		return quote(truncate(err.Error()))
	}
	raw, err := json.Marshal(v)
	if err != nil {
		return quote(fmt.Sprintf("<unencodable %T>", v))
	}
	if len(raw) > maxValueLen {
		return quote(truncate(string(raw)))
	}
	return string(raw)
}

// sensitiveKey 判定字段名是否涉及凭据；命中则值不落盘。
//
// 用子串匹配而非白名单：调用方可能写 access_token / accessToken / X-Api-Key，
// 宁可多拦（把非敏感字段标成 ***）也不能漏。
func sensitiveKey(key string) bool {
	k := strings.ToLower(key)
	for _, bad := range []string{"token", "secret", "password", "passwd", "authorization", "api_key", "apikey", "api-key", "cookie", "credential", "signature"} {
		if strings.Contains(k, bad) {
			return true
		}
	}
	return false
}

// quote 用 encoding/json 编码字符串（处理引号、换行、非 ASCII 的安全性）。
func quote(s string) string {
	b, err := json.Marshal(s)
	if err != nil {
		return `"<unencodable>"`
	}
	return string(b)
}

// truncate 截断超长字符串并留下标记，防止日志被单个字段撑爆。
func truncate(s string) string {
	if len(s) <= maxValueLen {
		return s
	}
	// 按字节截断可能切坏 UTF-8；退到最后一个完整字符边界。
	cut := maxValueLen
	for cut > 0 && !utf8Start(s[cut]) {
		cut--
	}
	return s[:cut] + "…(truncated)"
}

// utf8Start 判断字节是否为 UTF-8 首字节（0xxxxxxx 或 11xxxxxx）。
func utf8Start(b byte) bool { return b&0xC0 != 0x80 }

// rotatingFile 是按大小轮转的文件写入器：超过 MaxBytes 时把当前文件改名为 .1，
// 历史文件依次后移，仅保留 MaxBackups 个。
type rotatingFile struct {
	path       string
	maxBytes   int64
	maxBackups int
	file       *os.File
	size       int64
}

// openRotatingFile 打开（或创建）日志文件，并继承其当前大小以便正确地触发轮转。
func openRotatingFile(path string, maxBytes int64, maxBackups int) (*rotatingFile, error) {
	if maxBytes <= 0 {
		maxBytes = defaultMaxBytes
	}
	if maxBackups == 0 {
		maxBackups = defaultMaxBackups
	}
	if dir := filepath.Dir(path); dir != "" && dir != "." {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return nil, fmt.Errorf("创建日志目录 %s 失败: %w", dir, err)
		}
	}
	// 0600：日志里可能有用户 ID、上游响应摘要等，不应让同机其他用户读到。
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return nil, fmt.Errorf("打开日志文件 %s 失败: %w", path, err)
	}
	info, statErr := f.Stat()
	if statErr != nil {
		_ = f.Close()
		return nil, fmt.Errorf("读取日志文件状态失败: %w", statErr)
	}
	return &rotatingFile{path: path, maxBytes: maxBytes, maxBackups: maxBackups, file: f, size: info.Size()}, nil
}

// Write 实现 io.Writer：先判断写入后是否超限，超限则先轮转再写。
func (r *rotatingFile) Write(p []byte) (int, error) {
	if r.file == nil {
		return 0, errors.New("logging: 日志文件已关闭")
	}
	// 单条记录本身就超过上限时不再轮转（否则会陷入"刚写完就切"的死循环）。
	if r.maxBackups >= 0 && r.size > 0 && r.size+int64(len(p)) > r.maxBytes {
		if err := r.rotate(); err != nil {
			// 轮转失败不阻塞写：继续写当前文件，避免因为磁盘问题丢日志。
			if _, werr := r.file.Write(p); werr != nil {
				return 0, werr
			}
			r.size += int64(len(p))
			return len(p), nil
		}
	}
	n, err := r.file.Write(p)
	r.size += int64(n)
	return n, err
}

// rotate 执行 .N 后移 + 当前文件更名 + 重开，全程不改变 r.path。
func (r *rotatingFile) rotate() error {
	if err := r.file.Close(); err != nil {
		return err
	}
	r.file = nil
	// Windows 的 os.Rename 不能覆盖已存在目标，必须自高向低先删后移。
	for i := r.maxBackups - 1; i >= 1; i-- {
		_ = os.Remove(backupName(r.path, i+1))
		_ = os.Rename(backupName(r.path, i), backupName(r.path, i+1))
	}
	if r.maxBackups > 0 {
		if err := os.Rename(r.path, backupName(r.path, 1)); err != nil {
			// 更名失败（如文件被占用）：重新打开原文件继续写，绝不因轮转失败丢日志。
			f, oerr := os.OpenFile(r.path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
			if oerr != nil {
				return oerr
			}
			r.file = f
			r.size = 0
			return err
		}
	}
	f, err := os.OpenFile(r.path, os.O_CREATE|os.O_WRONLY|os.O_APPEND|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	r.file = f
	r.size = 0
	return nil
}

// Close 关闭底层文件。
func (r *rotatingFile) Close() error {
	if r.file == nil {
		return nil
	}
	err := r.file.Close()
	r.file = nil
	return err
}

// backupName 生成第 n 个历史文件名（path.1、path.2……）。
func backupName(path string, n int) string {
	return fmt.Sprintf("%s.%d", path, n)
}
