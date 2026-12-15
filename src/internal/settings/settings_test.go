// settings_test.go 覆盖桌面端设置文件的读写与端口折算：
// 读坏文件必须回默认值（不能让程序起不来），保存必须拒绝不可用端口。

package settings

import (
	"net"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// 没配过时保持既有行为：固定 7864，而不是升级后端口突然变随机。
func TestDefaultSettingsKeepFixedPort(t *testing.T) {
	s, err := LoadSettings(t.TempDir())
	if err != nil {
		t.Fatalf("空目录应返回默认值而不是错误：%v", err)
	}
	if s.PortMode != PortModeFixed || s.Port != DefaultPort {
		t.Fatalf("默认设置 = %+v，期望 fixed/%d", s, DefaultPort)
	}
	if got := s.ListenAddr(); got != "127.0.0.1:7864" {
		t.Fatalf("默认监听地址 = %q", got)
	}
}

// auto 折成 :0：由内核挑空闲端口，后续菜单/控制台用实际监听值。
func TestSettingsAutoListenAddrUsesZeroPort(t *testing.T) {
	s := Settings{PortMode: PortModeAuto}
	if got := s.ListenAddr(); got != "127.0.0.1:0" {
		t.Fatalf("auto 监听地址 = %q，期望 127.0.0.1:0", got)
	}
}

// 保存后原样读回，且权限不放宽到 0644。
func TestSaveSettingsRoundTrip(t *testing.T) {
	dir := t.TempDir()
	want := Settings{PortMode: PortModeFixed, Port: 18080}
	if err := SaveSettings(dir, want); err != nil {
		t.Fatalf("SaveSettings: %v", err)
	}
	got, err := LoadSettings(dir)
	if err != nil {
		t.Fatalf("LoadSettings: %v", err)
	}
	if got != want {
		t.Fatalf("读回 %+v，期望 %+v", got, want)
	}
	info, err := os.Stat(SettingsPath(dir))
	if err != nil {
		t.Fatalf("Stat: %v", err)
	}
	// Windows 上 Mode().Perm() 恒为 0666（权限由 DACL 表达，chmod 只动只读位），
	// 这条 POSIX 位断言在那里没有意义：实际保证是数据目录的受保护 DACL
	// （platform.HardenDir）被子文件继承，由 platform 包的用例负责验证。
	if runtime.GOOS != "windows" {
		if perm := info.Mode().Perm(); perm&0o077 != 0 {
			t.Fatalf("设置文件权限 %o 对组/其他用户开放", perm)
		}
	}
}

// 坏 JSON 回默认值并带原因：调用方可以告警，但程序照常启动。
func TestLoadSettingsCorruptFallsBack(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(SettingsPath(dir), []byte("{not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	got, err := LoadSettings(dir)
	if err == nil {
		t.Fatal("坏 JSON 应返回错误供调用方告警")
	}
	if !strings.Contains(err.Error(), "解析") {
		t.Fatalf("错误应说明是解析失败：%v", err)
	}
	if got != DefaultSettings() {
		t.Fatalf("坏 JSON 应回默认值，实际 %+v", got)
	}
}

// 未知端口模式按 fixed 处理，避免手改文件写成 "random" 后监听 :0 却不自知。
func TestSettingsNormalizeUnknownMode(t *testing.T) {
	s := Settings{PortMode: "RANDOM", Port: 0}.Normalize()
	if s.PortMode != PortModeFixed || s.Port != DefaultPort {
		t.Fatalf("归一化结果 = %+v", s)
	}
}

// 保存前必须拦住不可用端口：0/负值/超界/特权端口都拒绝，并给出可操作提示。
func TestSaveSettingsRejectsBadPort(t *testing.T) {
	cases := []struct {
		name string
		port int
		want string
	}{
		{"超上限", 70000, "1024–65535"},
		{"特权端口", 80, "1024–65535"},
		{"负数被当缺省", -1, ""}, // Normalize 会把它折成 7864，属于合法保存
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			err := SaveSettings(t.TempDir(), Settings{PortMode: PortModeFixed, Port: c.port})
			if c.want == "" {
				if err != nil {
					t.Fatalf("应被归一化成合法端口，实际报错：%v", err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Fatalf("端口 %d 应被拒绝且提示 %q，实际 err=%v", c.port, c.want, err)
			}
		})
	}
}

// auto 模式不校验 Port（用户可能上次填过非法值又切回自动）。
func TestSaveSettingsAutoIgnoresPort(t *testing.T) {
	if err := SaveSettings(t.TempDir(), Settings{PortMode: PortModeAuto, Port: 70000}); err != nil {
		t.Fatalf("auto 模式不该因 Port 字段报错：%v", err)
	}
}

// SettingsPath 必须落在数据目录下（uninstall/排障都按这个位置找）。
func TestSettingsPathInDataDir(t *testing.T) {
	dir := filepath.Join("tmp", "data")
	if got := SettingsPath(dir); got != filepath.Join(dir, SettingsFileName) {
		t.Fatalf("SettingsPath = %q", got)
	}
}

// ProbePort 先占后放：同一端口自持有期间探测必须失败、释放后必须成功。
// 用真绑而不是打桩，是因为这段代码的价值就在"真的去内核问一句"。
func TestProbePort(t *testing.T) {
	probe, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Skipf("本机无法起监听（%v），跳过端口探测用例", err)
	}
	port := probe.Addr().(*net.TCPAddr).Port
	if err := ProbePort(port); err == nil {
		probe.Close()
		t.Fatal("端口正被本测试占用，ProbePort 应返回错误")
	}
	if err := probe.Close(); err != nil {
		t.Fatalf("关闭探测用的监听失败：%v", err)
	}
	if err := ProbePort(port); err != nil {
		t.Fatalf("端口已释放，ProbePort 应成功，实际 %v", err)
	}
}
