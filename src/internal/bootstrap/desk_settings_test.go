// desk_settings_test.go 覆盖桌面端系统设置（端口自动/手动）与启动流程的衔接：
// 桌面形态读 settings.json，显式 -listen-addr 优先，命令行形态完全不碰。

package bootstrap

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"codefree2api/internal/config"
	"codefree2api/internal/settings"
)

// useDesktopShell 让纯逻辑用例在无 desktop 标签的测试构建里也进入桌面分支。
// 真实构建的默认值由 build tags 决定（desktopShellBuilt），这里只临时掀开关。
func useDesktopShell(t *testing.T) {
	t.Helper()
	prev := desktopShellEnabled
	desktopShellEnabled = true
	t.Cleanup(func() { desktopShellEnabled = prev })
}

// 桌面形态 + auto：监听地址应折成 :0（内核挑空闲端口）。
func TestApplyDesktopPortSettingsAuto(t *testing.T) {
	useDesktopShell(t)
	dir := t.TempDir()
	if err := settings.SaveSettings(dir, settings.Settings{PortMode: settings.PortModeAuto}); err != nil {
		t.Fatal(err)
	}
	cfg := &config.Config{DataDir: dir, ListenAddr: "127.0.0.1:7864"}
	var stderr bytes.Buffer
	applyDesktopPortSettings(cfg, []string{"-desktop"}, &stderr)
	if cfg.ListenAddr != "127.0.0.1:0" {
		t.Fatalf("监听地址 = %q，期望 127.0.0.1:0", cfg.ListenAddr)
	}
	if stderr.Len() != 0 {
		t.Fatalf("合法设置不该告警：%s", stderr.String())
	}
}

// 桌面形态 + fixed：用文件里的端口。
func TestApplyDesktopPortSettingsFixed(t *testing.T) {
	useDesktopShell(t)
	dir := t.TempDir()
	if err := settings.SaveSettings(dir, settings.Settings{PortMode: settings.PortModeFixed, Port: 18080}); err != nil {
		t.Fatal(err)
	}
	cfg := &config.Config{DataDir: dir, ListenAddr: "127.0.0.1:7864"}
	applyDesktopPortSettings(cfg, []string{"-desktop"}, &bytes.Buffer{})
	if cfg.ListenAddr != "127.0.0.1:18080" {
		t.Fatalf("监听地址 = %q", cfg.ListenAddr)
	}
}

// 没写过设置文件：保持 config 的默认端口，不硬塞 7864（用户可能在 config.yaml 里改过）。
func TestApplyDesktopPortSettingsNoFileKeepsConfig(t *testing.T) {
	useDesktopShell(t)
	cfg := &config.Config{DataDir: t.TempDir(), ListenAddr: "127.0.0.1:19000"}
	applyDesktopPortSettings(cfg, []string{"-desktop"}, &bytes.Buffer{})
	if cfg.ListenAddr != "127.0.0.1:19000" {
		t.Fatalf("无设置文件时应保持 config 值，实际 %q", cfg.ListenAddr)
	}
}

// 显式 -listen-addr 优先（= 号写法与分开写法都算）。
func TestApplyDesktopPortSettingsExplicitFlagWins(t *testing.T) {
	useDesktopShell(t)
	dir := t.TempDir()
	if err := settings.SaveSettings(dir, settings.Settings{PortMode: settings.PortModeAuto}); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{
		{"-desktop", "-listen-addr", "127.0.0.1:19999"},
		{"-desktop", "-listen-addr=127.0.0.1:19998"},
	} {
		cfg := &config.Config{DataDir: dir, ListenAddr: "127.0.0.1:19999"}
		applyDesktopPortSettings(cfg, args, &bytes.Buffer{})
		if cfg.ListenAddr != "127.0.0.1:19999" {
			t.Fatalf("args=%v 时设置页不应覆盖显式参数，实际 %q", args, cfg.ListenAddr)
		}
	}
}

// 非桌面构建：设置文件存在也不生效（避免"设置了却不按它来"的困惑）。
func TestApplyDesktopPortSettingsIgnoresNonDesktop(t *testing.T) {
	if desktopShellEnabled {
		t.Skip("本测试构建带 desktop 标签，跳过非桌面分支断言")
	}
	dir := t.TempDir()
	if err := settings.SaveSettings(dir, settings.Settings{PortMode: settings.PortModeAuto}); err != nil {
		t.Fatal(err)
	}
	cfg := &config.Config{DataDir: dir, ListenAddr: "127.0.0.1:7864"}
	applyDesktopPortSettings(cfg, []string{"-listen-addr", "127.0.0.1:7864"}, &bytes.Buffer{})
	if cfg.ListenAddr != "127.0.0.1:7864" {
		t.Fatalf("命令行形态不该读 settings.json，实际 %q", cfg.ListenAddr)
	}
}

// 坏文件：回默认端口 + 一句人话，不阻断启动。
func TestApplyDesktopPortSettingsCorruptWarns(t *testing.T) {
	useDesktopShell(t)
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, settings.SettingsFileName), []byte("{oops"), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg := &config.Config{DataDir: dir, ListenAddr: "127.0.0.1:7864"}
	var stderr bytes.Buffer
	applyDesktopPortSettings(cfg, []string{"-desktop"}, &stderr)
	if cfg.ListenAddr != settings.DefaultSettings().ListenAddr() {
		t.Fatalf("坏文件应回默认端口，实际 %q", cfg.ListenAddr)
	}
	if !strings.Contains(stderr.String(), "警告") {
		t.Fatalf("坏文件应留告警，实际 %q", stderr.String())
	}
}

// 设置口只注入桌面形态；判据是"构建带 GUI"，不是命令行里有没有 -desktop。
func TestDesktopSettingsForOnlyDesktop(t *testing.T) {
	useDesktopShell(t)
	app := &application{cfg: &config.Config{DataDir: t.TempDir()}, args: []string{"-listen-addr", "127.0.0.1:7864"}}
	if got := desktopSettingsFor(app); got == nil {
		t.Fatal("桌面构建即使没写 -desktop（双击 .app / 快捷方式）也应注入设置读写口")
	}

	prev := desktopShellEnabled
	desktopShellEnabled = false
	t.Cleanup(func() { desktopShellEnabled = prev })
	if got := desktopSettingsFor(app); got != nil {
		t.Fatalf("非桌面构建应返回 nil，实际 %T", got)
	}
}

// 设置读写口必须真的落到 dataDir/settings.json，而不是只返回一个接口。
func TestDesktopSettingsStoreRoundTrip(t *testing.T) {
	dir := t.TempDir()
	store := desktopSettingsStore{dataDir: dir}
	want := settings.Settings{PortMode: settings.PortModeFixed, Port: 18081}
	if err := store.SavePortSettings(want); err != nil {
		t.Fatalf("保存设置失败：%v", err)
	}
	got, err := store.LoadPortSettings()
	if err != nil {
		t.Fatalf("读取设置失败：%v", err)
	}
	if got.PortMode != want.PortMode || got.Port != want.Port {
		t.Fatalf("设置往返 = %+v，期望 %+v", got, want)
	}
}
