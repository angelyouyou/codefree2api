// desktop_darwin.h 是 macOS 菜单栏（AppKit）薄壳的 C 接口。
//
// 只有 AppKit 调用住在这里，业务逻辑一律留在 Go 侧：cgo 代码在本仓库是"只能在 macOS
// 上编译"的特殊存在，能少一行就少一行。所有函数都必须在主线程调用（由 Go 侧先用
// runtime.LockOSThread 固定），只有 cf_macos_schedule_rebuild 会把调用转发到主线程。
//
// 返回值约定：指针型返回值均已 retain，由 Go 侧用对应的 *_release 释放；
// 字符串型返回值是用 strdup 复制出来的，由调用方 free。

#ifndef CODEFREE_DESKTOP_DARWIN_H
#define CODEFREE_DESKTOP_DARWIN_H

// 由 Go 侧 //export 提供：菜单项被点击时按 tag（= 菜单模型下标）回调。
extern void cfMacAction(unsigned long tag);

// 由 Go 侧 //export 提供：在主线程上按最新菜单模型重建菜单内容。
extern void cfMacRebuildMenu(void);

// cf_macos_init 准备 NSApplication（含 Accessory 激活策略，避免抢焦点）。
void cf_macos_init(void);

// cf_macos_is_main_thread 回答"当前是不是进程主线程"，1 = 是。
// AppKit 只能主线程用：Go 侧 Run 先查它，不是主线程就降级成无界面，而不是 abort。
int cf_macos_is_main_thread(void);

// cf_macos_status_item_create 在状态栏创建一项，图标用 SF Symbol 模板图。
// 系统符号不可用（macOS 10.15 及更早）时改用 fallback_title 文字，绝不静默消失。
void *cf_macos_status_item_create(const char *tooltip, const char *fallback_title);

// cf_macos_status_item_set_tooltip 更新悬停提示。
void cf_macos_status_item_set_tooltip(void *item, const char *tooltip);

// cf_macos_menu_create 创建一个不自动启停菜单项的 NSMenu。
void *cf_macos_menu_create(void);

// cf_macos_menu_clear 清空菜单（重建时用）。
void cf_macos_menu_clear(void *menu);

// cf_macos_menu_add 追加一项；is_separator 非 0 时其余参数被忽略。
// symbol 是 SF Symbol 名（如 "globe"），NULL 或系统符号不可用（macOS 10.15 及更早）时不画图标。
void cf_macos_menu_add(void *menu, const char *title, int enabled, int checked,
                       int is_separator, unsigned long tag, const char *symbol);

// cf_macos_status_item_attach_menu 把菜单挂到状态栏图标上（左键点击弹出）。
void cf_macos_status_item_attach_menu(void *item, void *menu);

// cf_macos_run 跑 NSApp 事件循环，直到 cf_macos_terminate。
void cf_macos_run(void);

// cf_macos_terminate 请求退出事件循环（内部转到主线程）。
void cf_macos_terminate(void);

// cf_macos_schedule_rebuild 请求在主线程上重建菜单（Go 侧任意 goroutine 可调）。
void cf_macos_schedule_rebuild(void);

// cf_macos_status_item_remove 把图标从状态栏移除（负向对照与退出清理都用它）。
void cf_macos_status_item_remove(void *item);

// cf_macos_status_item_release / cf_macos_menu_release 释放 retain 计数。
void cf_macos_status_item_release(void *item);
void cf_macos_menu_release(void *menu);

// ---- 以下是自检用的读回接口：只读，不改状态 ----

int cf_macos_status_item_valid(void *item);
int cf_macos_status_item_is_template(void *item);
int cf_macos_status_item_visible(void *item);

// cf_macos_status_item_state 返回 0..3：0 无 button / 1 无窗口 / 2 窗口不可见 / 3 窗口可见。
// 判据是 button 的所属窗口，不是 [item isVisible]（后者是可写属性，移除后不翻转）。
int cf_macos_status_item_state(void *item);

// cf_macos_status_item_probe 把状态与诊断字段写进 buf（自检失败时打印真实状态用）。
void cf_macos_status_item_probe(void *item, char *buf, int buflen);

// cf_macos_pump 转一小会儿运行循环，等 AppKit 把主线程上的收尾事务做完再断言。
void cf_macos_pump(double seconds);
int cf_macos_menu_count(void *menu);
int cf_macos_menu_enabled(void *menu, int index);
int cf_macos_menu_checked(void *menu, int index);
int cf_macos_menu_is_separator(void *menu, int index);

// cf_macos_menu_has_image 回答第 index 项是否挂了图标（自检断言用）。
int cf_macos_menu_has_image(void *menu, int index);

// cf_macos_menu_image_width 读回第 index 项图标的排版宽度（pt，0 = 无图或宽度为 0）。
int cf_macos_menu_image_width(void *menu, int index);

// cf_macos_menu_title 返回 strdup 的标题，调用方负责 free。
char *cf_macos_menu_title(void *menu, int index);

// cf_macos_activation_policy 返回当前 NSApplicationActivationPolicy，供自检断言。
int cf_macos_activation_policy(void);

// cf_macos_show_alert 弹出阻塞式系统提示框；is_error 非 0 时用警告样式。
// 仅主线程可用；无 GUI 会话或异常时打印到 stderr 后返回，绝不 abort 进程。
void cf_macos_show_alert(const char *title, const char *message, int is_error);

#endif
