// icons.go 提供嵌入二进制的托盘图标。
//
// 为什么内嵌而不是读文件：发布包里 exe 可能被拷到任意目录（U 盘、桌面、别的机器），
// 外部图标文件一旦缺位，托盘会静默退回系统默认图标——用户只会觉得"图标有点怪"，
// 不会报 bug。内嵌之后图标跟着可执行文件走，不存在这个失败模式。
//
// 字节来源：`scripts/build/gen-icons.py` 生成的 `packaging/icons/tray.ico` 的副本
// （`go:embed` 只能引用包内路径，所以由脚本同步写一份到 assets/）。不要手改本目录下的二进制。
package desktop

import _ "embed"

// trayICO 是 Windows 托盘用的 .ico 内容（16/24/32/48 四个尺寸）。
//
//go:embed assets/tray.ico
var trayICO []byte

// TrayICO 返回托盘图标字节；调用方负责落盘或转成平台句柄。
//
// 返回的是内部切片，调用方不得修改；需要写入文件时直接整体写即可。
func TrayICO() []byte { return trayICO }
