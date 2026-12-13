# 图标资源（由脚本生成，请勿手改二进制）

全部产物都由 `scripts/build/gen-icons.py` 生成：改动只改脚本，然后重跑一遍。

```bash
python scripts/build/gen-icons.py          # .ico / .icns / 预览图 / go:embed 副本
cd src && go run ./cmd/winres        # .ico → Windows 资源段（.syso）
```

图形是**品牌蓝底（`#2563eb`，与控制台 `--brand` 同值）+ 白色穿越箭头 + 青绿节点**，
16px 下仍能看出"方块 + 亮箭头"。

| 文件 | 用途 | 状态 |
| --- | --- | --- |
| `tray.ico` | Windows 托盘图标（16/24/32/48 多尺寸） | 已生成，**已嵌入二进制并实测非默认句柄** |
| `app.ico` | Windows **exe 文件图标**（16~256，含大图标视图用的 256） | 已生成，**已进 `.rsrc` 段并逐字节核对**（见下） |
| `preview-128.png` | 预览图，方便人眼检查 + 供文档引用 | 已生成 |
| `IconTemplate.png` / `IconTemplate@2x.png` | macOS 菜单栏模板图（纯黑 + alpha） | 已生成；**当前实现不用它们**——菜单栏图标走 SF Symbol + `setTemplate:YES`（矢量、随系统字号缩放）。留着是为了「SF Symbol 不可用/要换自定义造型」时能直接接上 |
| `Icon.icns` | macOS `.app` 图标 | 已生成，**尚未接入 `bundle.sh`**（见下） |

## Windows 侧是怎么接上的

1. `scripts/build/gen-icons.py` 同时把 `tray.ico` 复制到 `src/internal/desktop/assets/tray.ico`——
   `go:embed` 只能引用包内路径，所以必须有一份在包里（这是唯一一份"副本"，源头仍是脚本）。
2. `src/internal/desktop/icons.go` 用 `//go:embed assets/tray.ico` 把字节打进二进制并暴露
   `desktop.TrayICO()`。
3. `cmd/server/desktop_windows.go` 的 `iconHandle()` 把字节写到 `<数据目录>/tray.ico`，再用
   `LoadImageW(..., IMAGE_ICON, SM_CXSMICON, SM_CYSMICON, LR_LOADFROMFILE)` 换成 `HICON`；
   任何一步失败都静默退回 `IDI_APPLICATION`（图标不显示是小事，托盘起不来是大事）。
4. `-desktop-selftest` 断言 `hIcon != LoadIconW(nil, IDI_APPLICATION)`，并把它打印出来：

   ```text
   OK   托盘用的是自带 .ico（非系统默认图标）  [hIcon=0xe902ed，默认=0x1002b]
   ```

   这一项能自动化，是因为"加载成功"和"退回默认"拿到的是不同句柄；外观好不好看仍然只能人看。

## Windows exe 文件图标（本轮已接上）

`-H windowsgui` 只决定子系统，不决定图标。exe 的文件图标只能来自 PE 的 `.rsrc` 段，而 Go
只认"与包放在一起的 `.syso`"。本机没有 `windres` / `rc.exe`，所以图标资源是**纯 Go 手拼字节**
生成的：

| 环节 | 文件 | 干什么 |
| --- | --- | --- |
| 生成 | `src/cmd/winres/main.go` | `.ico` → `RT_ICON` + `RT_GROUP_ICON` 资源树 → `.rsrc` 段 → COFF 目标文件 |
| 产物 | `src/cmd/server/rsrc_windows_{amd64,arm64}.syso` | 按架构分开（COFF 机器类型与重定位类型都不同），提交进仓库 |
| 单测 | `src/cmd/winres/main_test.go` | 6 例：ICO 解析、资源树布局、重定位位置、COFF 头、对齐、`-check` 能抓不同步 |
| 核对 | `scripts/gates/check-exe-icon.py` | **另写一份 PE 解析器**，读链接后的 exe，逐张比对 `RT_ICON` 字节与源 `.ico` |
| 兜底 | `scripts/gates/check-winres.py` | CI 一步跑完：`-check`（生成物是否同步）+ 上面那份 exe 核对 |

一个细节值得记下来：资源目录里存的 `OffsetToData` 是**最终映像的 RVA**，而 `.rsrc` 落在哪个
RVA 要等链接才知道，所以那一格必须留 `ADDR32NB` 重定位（amd64 类型 3、arm64 类型 2）由链接器
填。少了它，`go build` 照样成功，但图标会变成空白或在"大图标"视图里画成乱码。

实测（本机 Windows amd64 构建机）：

```text
[amd64] cli-amd64.exe（资源段 22096 B）
    16×16  …  256×256  bytes=9991  ✓ 与源图一致
✓ 图标资源检查通过（58 项断言）
```

**已证明的是**：资源树结构合法、七张图的字节与源 `.ico` 一致、两个架构都能链接、exe 仍能启动。
**没证明的是**：Explorer 里的实际观感（缩放算法、深色主题下的观感）——这个只能人看。

## macOS 侧还差什么（不在本轮范围）

- `bundle.sh` 目前**没有**把 `Icon.icns` 拷进 `Contents/Resources/`，也没有写
  `CFBundleIconFile`。图标文件已就位，接线是两行的事，但因为无法在本机验证 `.app` 的
  Finder/Dock 表现只能真机看，避免出现"文件在包里但界面不对"的半成品。
- 菜单栏模板图要等 `NSStatusItem` 落地才有消费者。

## 为什么用脚本画而不接受"设计稿"

图标要在 16px 下仍然认得出，必须按尺寸重画细节。脚本保证几份产物来自同一份几何定义；
换成人工导出，改一次就要重新对齐所有文件，且没人能审查"改了什么"。
