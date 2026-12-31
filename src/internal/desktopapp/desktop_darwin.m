// desktop_darwin.m 是 macOS 菜单栏的 AppKit 薄壳。
//
// 刻意不用 ARC：这里的对象所有权要交给 Go 侧（Go 用 void* 持有，靠显式
// retain/release 配对），ARC 会让"谁持有"这件事在 cgo 边界上变得看不出来。
// 每个入口都带 @autoreleasepool，避免 AppKit 在 Go 调用的线程上堆积临时对象。
//
// 所有函数都假定调用方在**进程主线程**上（Go 侧靠 run() 把主 goroutine 让给事件循环来保证，
// 见 desktopNeedsMainThread）；光有 runtime.LockOSThread 不够——它只钉住当前线程，不保证是主线程。
// 唯一例外是 cf_macos_schedule_rebuild，它自己把工作转回主线程。
// 每个入口都兜了 @catch：AppKit 在无图形会话里抛 NSException，而 ObjC 未捕获异常会 abort 进程，
// 那会把"这台机器起不了菜单栏"变成"服务崩了"。
//
// 为什么这里必须有 `//go:build desktop && cgo`：
//   Go 对**目标平台上的**非 Go 源文件有硬规则——只要目录里出现 .m 而本次构建没开 cgo，
//   `go build` 直接报 `Objective-C source files not allowed when not using cgo or SWIG`。
//   这不是编译错误而是"包不合法"，所以 `GOOS=darwin CGO_ENABLED=0 go build -tags desktop`
//   （我们有意保留的降级路径：没有 clang 的机器仍要能编出能跑的服务）会被它挡住。
//   Go 1.17 起 `//go:build` 行在 .c/.m/.s 里同样生效，于是加 `&& cgo`：
//   没开 cgo 时这个文件对整个包不可见，desktop_stub.go 接手。

//go:build desktop && cgo

#import <Cocoa/Cocoa.h>
#import <dispatch/dispatch.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>

#include "desktop_darwin.h"
#include "product_name.h"

// CFMenuTarget 是菜单项的 target：点击后只把 tag 交回 Go，不在这里做任何业务。
@interface CFMenuTarget : NSObject
- (void)clicked:(id)sender;
@end

@implementation CFMenuTarget
- (void)clicked:(id)sender {
	NSMenuItem *item = (NSMenuItem *)sender;
	cfMacAction((unsigned long)[item tag]);
}
@end

static NSStatusItem *gItem = nil;
static CFMenuTarget *gTarget = nil;

// ensure_app 保证 NSApplication 存在且不抢焦点。
//
// LSUIElement=true 只去掉 Dock 图标；如果不同时设成 Accessory，应用仍可能在
// 打开控制台时抢焦点、把用户正在用的窗口切走（设计文档 §9.3 已知坑 3）。
static void ensure_app(void) {
	if (NSApp == nil) {
		[NSApplication sharedApplication];
	}
	[NSApp setActivationPolicy:NSApplicationActivationPolicyAccessory];
}

void cf_macos_init(void) {
	@autoreleasepool {
		@try {
			ensure_app();
			if (gTarget == nil) {
				gTarget = [[CFMenuTarget alloc] init];
			}
		} @catch (NSException *e) {
			// 没有 WindowServer 会话时（CI、SSH、launchd 早期）AppKit 会抛 NSException，
			// 而 ObjC 未捕获异常默认让进程 abort——那会把"这台机器起不了菜单栏"
			// 变成"服务崩了"。这里降级成打印 + 继续，由 Go 侧按无界面运行处理。
			fprintf(stderr, "菜单栏初始化失败（%s）：%s\n",
			        [[e name] UTF8String], [[e reason] UTF8String]);
		}
	}
}

int cf_macos_activation_policy(void) {
	if (NSApp == nil) {
		return -1;
	}
	return (int)[NSApp activationPolicy];
}

void cf_macos_show_alert(const char *title, const char *message, int is_error) {
	if (![NSThread isMainThread]) {
		fprintf(stderr, "提示框跳过：当前不在进程主线程。\n");
		return;
	}
	@autoreleasepool {
		@try {
			ensure_app();
			NSAlert *alert = [[NSAlert alloc] init];
			[alert setMessageText:(title != NULL) ? [NSString stringWithUTF8String:title] : @CODEFREE_PRODUCT_NAME];
			[alert setInformativeText:(message != NULL) ? [NSString stringWithUTF8String:message] : @""];
			[alert setAlertStyle:(is_error != 0) ? NSAlertStyleWarning : NSAlertStyleInformational];
			[alert addButtonWithTitle:@"好"];
			[NSApp activateIgnoringOtherApps:YES];
			[alert runModal];
			[alert release];
		} @catch (NSException *e) {
			fprintf(stderr, "提示框显示失败（%s）：%s\n",
			        [[e name] UTF8String], [[e reason] UTF8String]);
		}
	}
}

void *cf_macos_status_item_create(const char *tooltip, const char *fallback_title) {
	@autoreleasepool {
		@try {
		ensure_app();
		NSStatusItem *item = [[NSStatusBar systemStatusBar]
		    statusItemWithLength:NSVariableStatusItemLength];
		if (item == nil) {
			return NULL;
		}
		[item retain];

		NSStatusBarButton *button = [item button];
		if (button != nil) {
			int icon_set = 0;
			if (@available(macOS 11.0, *)) {
				// 实心方框比细线圆环更有“托盘图标”的分量：16px 下轮廓仍然完整，
				// 白色双箭头作为负形也看得清；与品牌方图标的圆角方块同形。
				NSImage *image = [NSImage imageWithSystemSymbolName:@"arrow.left.arrow.right.square.fill"
				                           accessibilityDescription:@CODEFREE_PRODUCT_NAME];
				if (image != nil) {
					// 符号默认按 16pt 画，实心方块在 24pt 高的菜单栏里比邻居小一圈。
					// 这里把字号烘进 symbol configuration 再交给状态栏；只改 image.size
					// 会被 NSStatusBarButton 按原始 symbol 尺寸重新排版，实测无效。
					NSImageSymbolConfiguration *config =
					    [NSImageSymbolConfiguration configurationWithPointSize:18
					                                                    weight:NSFontWeightRegular];
					NSImage *configured = [image imageWithSymbolConfiguration:config];
					if (configured != nil) {
						image = configured;
					}
					// 模板图交给系统按深浅色反相，这就是 TC-MAC-03 的实现方式：
					// 不要自绘两套颜色（已知坑 4）。
					[image setTemplate:YES];
					[button setImage:image];
					icon_set = 1;
				}
			}
			if (!icon_set && fallback_title != NULL) {
				[button setTitle:[NSString stringWithUTF8String:fallback_title]];
			}
			if (tooltip != NULL) {
				[button setToolTip:[NSString stringWithUTF8String:tooltip]];
			}
		}
		gItem = item;
		return (void *)item;
		} @catch (NSException *e) {
			// NSStatusBar 在无 GUI 会话里会抛 NSException（实测 macOS runner 上就是这条）。
			// 兜住它，返回 NULL，让 Go 侧走"继续以无界面方式运行"的既有降级路径。
			fprintf(stderr, "菜单栏图标创建失败（%s）：%s\n",
			        [[e name] UTF8String], [[e reason] UTF8String]);
			return NULL;
		}
	}
}

void cf_macos_status_item_set_tooltip(void *itemPtr, const char *tooltip) {
	@autoreleasepool {
		NSStatusItem *item = (NSStatusItem *)itemPtr;
		if (item == nil || tooltip == NULL) {
			return;
		}
		NSStatusBarButton *button = [item button];
		if (button != nil) {
			[button setToolTip:[NSString stringWithUTF8String:tooltip]];
		}
	}
}

void *cf_macos_menu_create(void) {
	@autoreleasepool {
		NSMenu *menu = [[NSMenu alloc] initWithTitle:@CODEFREE_PRODUCT_NAME];
		// 关掉自动启停：菜单项的可用性完全以 Go 侧的菜单模型为准，
		// 否则 AppKit 会因为"没有 target/action"把项自动置灰，读回来和模型对不上。
		[menu setAutoenablesItems:NO];
		return (void *)menu;
	}
}

void cf_macos_menu_clear(void *menuPtr) {
	@autoreleasepool {
		NSMenu *menu = (NSMenu *)menuPtr;
		if (menu == nil) {
			return;
		}
		[menu removeAllItems];
	}
}

void cf_macos_menu_add(void *menuPtr, const char *title, int enabled, int checked,
                       int is_separator, unsigned long tag, const char *symbol) {
	@autoreleasepool {
		NSMenu *menu = (NSMenu *)menuPtr;
		if (menu == nil) {
			return;
		}
		if (is_separator != 0) {
			[menu addItem:[NSMenuItem separatorItem]];
			return;
		}
		NSMenuItem *item = [[NSMenuItem alloc] initWithTitle:@""
		                                             action:@selector(clicked:)
		                                      keyEquivalent:@""];
		[item setTarget:gTarget];
		[item setTag:(NSInteger)tag];
		if (title != NULL) {
			[item setTitle:[NSString stringWithUTF8String:title]];
		}
		// 图标用系统 SF Symbol（macOS 11+）：不用随包带图片，也能跟随深浅色与强调色。
		//
		// 为什么不用 `[item setImage:]`：macOS 26 的 NSMenu 改成了表视图驱动
		// （NSTableViewBackedMenuRepresentation），这时 NSMenuItem.image 不参与布局——
		// 菜单行里只有一个 _NSMenuItemTextField（x=14），图标视图根本不建，自检读回的
		// image 却仍然非 nil。实测（最小 AppKit 程序 + 状态栏真实点击路径）三种尺寸、
		// 先后顺序都不改变这个结果。改用 attributedTitle 里的 NSTextAttachment：
		// 附件走文本渲染路径，菜单一定画得出来，模板图也会跟着文字色调反相。
		NSString *label = title != NULL ? [NSString stringWithUTF8String:title] : @"";
		if (symbol != NULL) {
			if (@available(macOS 11.0, *)) {
			NSImage *image = [NSImage imageWithSystemSymbolName:[NSString stringWithUTF8String:symbol]
			                           accessibilityDescription:label];
			if (image != nil) {
				[image setSize:NSMakeSize(14, 14)];
				[image setTemplate:YES];
				NSTextAttachment *attachment = [[NSTextAttachment alloc] init];
				[attachment setImage:image];
				[attachment setBounds:NSMakeRect(0, -2, 14, 14)];
				NSMutableAttributedString *rich = [[NSMutableAttributedString alloc]
				    initWithAttributedString:[NSAttributedString attributedStringWithAttachment:attachment]];
				// 附件占位符本身没有文案，VoiceOver 会念“对象替换符”，这里给它挂上项目名。
				[rich addAttribute:NSAccessibilityDescriptionAttribute value:label range:NSMakeRange(0, 1)];
				[rich appendAttributedString:[[NSAttributedString alloc] initWithString:[@" " stringByAppendingString:label]
				                                                          attributes:@{NSFontAttributeName: [NSFont menuFontOfSize:0]}]];
				[item setAttributedTitle:rich];
				[attachment release];
			}
			}
		}
		if ([item attributedTitle] == nil) {
			[item setTitle:label];
		}
		[item setEnabled:(enabled != 0) ? YES : NO];
		[item setState:(checked != 0) ? NSControlStateValueOn : NSControlStateValueOff];
		[menu addItem:item];
		[item release];
	}
}

void cf_macos_status_item_attach_menu(void *itemPtr, void *menuPtr) {
	@autoreleasepool {
		NSStatusItem *item = (NSStatusItem *)itemPtr;
		if (item == nil) {
			return;
		}
		[item setMenu:(NSMenu *)menuPtr];
	}
}

// cf_macos_is_main_thread 回答"当前是不是进程主线程"，1 = 是。
//
// Go 侧 Run 用它决定要不要碰 AppKit：`go test -tags desktop` 在 macOS runner 上会编出真
// AppKit（宿主的 CGO_ENABLED 默认是 1），而测试里 run() 是从普通 goroutine 调的——不查这一下
// 就往 [NSApp run] 里走，只会得到 "signal arrived during cgo execution" 和一堆寄存器转储。
int cf_macos_is_main_thread(void) {
	return [NSThread isMainThread] ? 1 : 0;
}

void cf_macos_run(void) {
	// 兜底：AppKit 的事件循环只允许在主线程上跑。Go 侧 Run 已经先查过一次，这里再查一次，
	// 因为"在非主线程上 [NSApp run]"的后果是 abort（不是返回错误），一旦发生就是整个进程没了。
	if (![NSThread isMainThread]) {
		fprintf(stderr, "菜单栏事件循环跳过：当前不在进程主线程，AppKit 无法安全启动。\n");
		return;
	}
	@try {
		@autoreleasepool {
			ensure_app();
			[NSApp run];
		}
	} @catch (NSException *e) {
		// 事件循环自己抛异常的情况：打印后返回，Go 侧看到 Run 回来了就继续服务，
		// 不会把整个进程带崩（与"没有菜单栏"同一种降级）。
		fprintf(stderr, "菜单栏事件循环异常退出（%s）：%s\n",
		        [[e name] UTF8String], [[e reason] UTF8String]);
	}
}

void cf_macos_terminate(void) {
	dispatch_async(dispatch_get_main_queue(), ^{
		// 只调 stop: 不会立刻生效——事件循环停在等待下一个事件上。
		// 必须再投一个自定义事件把它踹醒，否则窗口关掉了循环还在睡。
		[NSApp stop:nil];
		NSEvent *event = [NSEvent otherEventWithType:NSEventTypeApplicationDefined
		                                    location:NSMakePoint(0, 0)
		                               modifierFlags:0
		                                   timestamp:0
		                                windowNumber:0
		                                     context:nil
		                                     subtype:0
		                                       data1:0
		                                       data2:0];
		[NSApp postEvent:event atStart:YES];
	});
}

void cf_macos_schedule_rebuild(void) {
	dispatch_async(dispatch_get_main_queue(), ^{
		cfMacRebuildMenu();
	});
}

void cf_macos_status_item_remove(void *itemPtr) {
	@autoreleasepool {
		NSStatusItem *item = (NSStatusItem *)itemPtr;
		if (item == nil) {
			return;
		}
		[item setMenu:nil];
		[[NSStatusBar systemStatusBar] removeStatusItem:item];
		if (gItem == item) {
			gItem = nil;
		}
	}
}

void cf_macos_status_item_release(void *itemPtr) {
	@autoreleasepool {
		NSStatusItem *item = (NSStatusItem *)itemPtr;
		if (item == nil) {
			return;
		}
		[item release];
	}
}

void cf_macos_menu_release(void *menuPtr) {
	@autoreleasepool {
		NSMenu *menu = (NSMenu *)menuPtr;
		if (menu == nil) {
			return;
		}
		[menu release];
	}
}

// ---- 自检读回 ----

int cf_macos_status_item_valid(void *itemPtr) {
	NSStatusItem *item = (NSStatusItem *)itemPtr;
	if (item == nil) {
		return 0;
	}
	return [item button] != nil ? 1 : 0;
}

int cf_macos_status_item_is_template(void *itemPtr) {
	@autoreleasepool {
		NSStatusItem *item = (NSStatusItem *)itemPtr;
		if (item == nil || [item button] == nil) {
			return 0;
		}
		NSImage *image = [[item button] image];
		if (image == nil) {
			return 0;
		}
		return [image isTemplate] ? 1 : 0;
	}
}

// cf_macos_status_item_state 把"这一项到底在不在状态栏里"做成 4 个可判定的状态：
//
//	0 = 连 button 都没有（对象没建好）
//	1 = 有 button 但 button.window == nil（项已脱离状态栏）
//	2 = 有窗口但窗口不可见（被移出 / 被收起）
//	3 = 窗口可见（真的挂在状态栏上）
//
// 为什么不直接用 [item isVisible]：那是**可写属性**（setVisible:），不是"当前是否在状态栏"
// 的实时读回。CI 第一次跑真 AppKit 时就撞上了——removeStatusItem: 之后它照样返回 YES，
// 于是"移除后必须查不到"这条负向对照必然失败，而它本来是用来证明第 3 步不是恒真的。
// 判据改成 button 的**所属窗口**：项在栏里时 button 一定有个可见窗口，被移除后窗口随之
// 消失或转为不可见，这是系统侧的事实，不是我们自己记的标记。
int cf_macos_status_item_state(void *itemPtr) {
	@autoreleasepool {
		NSStatusItem *item = (NSStatusItem *)itemPtr;
		if (item == nil) {
			return 0;
		}
		NSStatusBarButton *button = [item button];
		if (button == nil) {
			return 0;
		}
		NSWindow *window = [button window];
		if (window == nil) {
			return 1;
		}
		return [window isVisible] ? 3 : 2;
	}
}

int cf_macos_status_item_visible(void *itemPtr) {
	return cf_macos_status_item_state(itemPtr) == 3 ? 1 : 0;
}

// cf_macos_status_item_probe 把上面那个状态连同诊断字段写进 buf。
// 自检失败时把这段原样打出来——不然"负向对照失败"只会让人猜是移除没生效还是读回写错了。
void cf_macos_status_item_probe(void *itemPtr, char *buf, int buflen) {
	@autoreleasepool {
		if (buf == NULL || buflen <= 0) {
			return;
		}
		NSStatusItem *item = (NSStatusItem *)itemPtr;
		NSStatusBarButton *button = (item != nil) ? [item button] : nil;
		NSWindow *window = (button != nil) ? [button window] : nil;
		const char *cls = (window != nil) ? [[[window class] description] UTF8String] : "-";
		snprintf(buf, (size_t)buflen,
		         "state=%d button=%d window=%d windowVisible=%d windowClass=%s isVisibleProperty=%d",
		         cf_macos_status_item_state(itemPtr), button != nil ? 1 : 0, window != nil ? 1 : 0,
		         (window != nil && [window isVisible]) ? 1 : 0, cls,
		         (item != nil && [item isVisible]) ? 1 : 0);
	}
}

// cf_macos_pump 把当前运行循环转一会儿，让 AppKit 处理完排队的主线程事务。
//
// 移除状态栏项是主线程操作，移除后窗口的收尾可能排在下一轮循环里；紧接着读回会读到
// "还没收拾完"的中间态。自检在这里显式转一小会儿再断言，避免把时序问题记成功能问题。
void cf_macos_pump(double seconds) {
	@autoreleasepool {
		if (seconds <= 0.0) {
			seconds = 0.1;
		}
		[[NSRunLoop currentRunLoop] runUntilDate:[NSDate dateWithTimeIntervalSinceNow:seconds]];
	}
}

int cf_macos_menu_count(void *menuPtr) {
	NSMenu *menu = (NSMenu *)menuPtr;
	if (menu == nil) {
		return 0;
	}
	return (int)[menu numberOfItems];
}

static NSMenuItem *menu_item_at(void *menuPtr, int index) {
	NSMenu *menu = (NSMenu *)menuPtr;
	if (menu == nil || index < 0 || (NSInteger)index >= [menu numberOfItems]) {
		return nil;
	}
	return [menu itemAtIndex:(NSInteger)index];
}

int cf_macos_menu_enabled(void *menuPtr, int index) {
	NSMenuItem *item = menu_item_at(menuPtr, index);
	return (item != nil && [item isEnabled]) ? 1 : 0;
}

int cf_macos_menu_checked(void *menuPtr, int index) {
	NSMenuItem *item = menu_item_at(menuPtr, index);
	return (item != nil && [item state] == NSControlStateValueOn) ? 1 : 0;
}

int cf_macos_menu_is_separator(void *menuPtr, int index) {
	NSMenuItem *item = menu_item_at(menuPtr, index);
	return (item != nil && [item isSeparatorItem]) ? 1 : 0;
}

// menu_item_attachment_image 取菜单项图标：优先 attributedTitle 里的附件
// （macOS 26 上唯一真会被画出来的形态），退回 NSMenuItem.image。
static NSImage *menu_item_attachment_image(NSMenuItem *item) {
	if (item == nil) {
		return nil;
	}
	NSAttributedString *rich = [item attributedTitle];
	if (rich != nil && [rich length] > 0) {
		__block NSImage *found = nil;
		[rich enumerateAttribute:NSAttachmentAttributeName
		                 inRange:NSMakeRange(0, [rich length])
		                 options:0
		              usingBlock:^(id value, NSRange range, BOOL *stop) {
			if ([value isKindOfClass:[NSTextAttachment class]]) {
				found = [(NSTextAttachment *)value image];
				*stop = YES;
			}
		}];
		if (found != nil) {
			return found;
		}
	}
	return [item image];
}

int cf_macos_menu_has_image(void *menuPtr, int index) {
	return menu_item_attachment_image(menu_item_at(menuPtr, index)) != nil ? 1 : 0;
}

// cf_macos_menu_image_width 读回第 index 项图标的排版宽度（pt）。
// "有 image 对象"不代表"画得出来"：宽度为 0 时菜单不会占图标位，
// 自检必须看宽度，否则又会被 image != nil 这种假证据骗过去。
int cf_macos_menu_image_width(void *menuPtr, int index) {
	NSImage *image = menu_item_attachment_image(menu_item_at(menuPtr, index));
	if (image == nil) {
		return 0;
	}
	return (int)([image size].width + 0.5);
}

char *cf_macos_menu_title(void *menuPtr, int index) {
	@autoreleasepool {
		NSMenuItem *item = menu_item_at(menuPtr, index);
		if (item == nil) {
			return NULL;
		}
		NSString *text = [item title];
		NSAttributedString *rich = [item attributedTitle];
		if (rich != nil) {
			// attributedTitle 的 string 里图标是 U+FFFC（对象替换符），自检比的是文案。
			text = [rich string];
		}
		NSMutableString *clean = [NSMutableString stringWithCapacity:[text length]];
		for (NSUInteger i = 0; i < [text length]; i++) {
			unichar c = [text characterAtIndex:i];
			if (c == 0xFFFC) {
				continue;
			}
			[clean appendFormat:@"%C", c];
		}
		text = [clean stringByTrimmingCharactersInSet:[NSCharacterSet whitespaceCharacterSet]];
		const char *utf8 = [text UTF8String];
		if (utf8 == NULL) {
			return NULL;
		}
		return strdup(utf8);
	}
}
