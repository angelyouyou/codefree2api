// main.go 把 packaging/icons/app.ico 写进 Windows 可执行文件的资源段，产出 .syso。
//
// 为什么要自己拼字节：Windows 的 exe 文件图标只能来自 PE 的 `.rsrc` 段，而 Go 只认
// "与包放在一起的 `.syso`（COFF 目标文件）"，不认 `.rc`。常规做法是装 windres / rc.exe，
// 本机两者都没有（也没有 mingw 与 Windows SDK），所以这里按 COFF/PE 规范直接生成：
//
//	.ico → RT_ICON + RT_GROUP_ICON 资源树 → 一个 `.rsrc` 段 → COFF 目标文件
//
// 形状对齐 windres 的制品而不是自创：段头 + 一个段符号（含 aux 段定义）+ 数据项里的
// `OffsetToData` 用 ADDR32NB 重定位。最后这点是关键——资源目录里存的是**最终映像的 RVA**，
// 而 `.rsrc` 落在哪个 RVA 要等链接才知道，所以那一格必须在链接期由重定位填。
//
// 可复现：TimeDateStamp 恒为 0、无时间/路径信息，同样输入必然同样输出；`-check` 用来
// 在 CI 里断言"提交的 .syso 与重新生成的一致"，避免有人改了图标忘了重新生成。
//
// 用法：
//
//	go run ./cmd/winres                      # 生成两个架构的 .syso 到 ./cmd/server
//	go run ./cmd/winres -check               # 只校验，不一致则退出码 1
package main

import (
	"bytes"
	_ "embed"
	"encoding/binary"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
)

// 资源类型 ID（与 WinUser.h 的 RT_ICON / RT_GROUP_ICON / RT_VERSION / RT_MANIFEST 数值一致）。
const (
	rtIcon      = 3
	rtGroupIcon = 14
	rtVersion   = 16
	rtManifest  = 24
)

//go:embed app.manifest
var appManifestXML []byte

// COFF 机器类型与对应的"32 位 RVA 无基址"重定位类型。
//
// 重定位类型按架构不同（AMD64 是 3、ARM64 是 2），写错的话链接器会拒绝或算出错误地址，
// 且症状是"exe 里图标变成乱码/资源目录越界"，很难反推，所以这里按表来而不是猜。
type arch struct {
	gosuffix  string
	machine   uint16
	relocType uint16
}

var archs = []arch{
	{"amd64", 0x8664, 0x0003}, // IMAGE_FILE_MACHINE_AMD64 / IMAGE_REL_AMD64_ADDR32NB
	{"arm64", 0xAA64, 0x0002}, // IMAGE_FILE_MACHINE_ARM64 / IMAGE_REL_ARM64_ADDR32NB
}

// 段特性：已初始化数据 + 可读（资源段不需要可写/可执行）。
const sectionCharacteristics = 0x40000040

// PE/ICO 二进制结构的固定尺寸与标志位。
//
// 这些数字全部来自格式规范，散在函数里时无法判断"16 是头长度还是某个偏移"：
//   - IMAGE_RESOURCE_DIRECTORY：4 个 DWORD + 2 个 WORD = 16 字节；
//   - IMAGE_RESOURCE_DIRECTORY_ENTRY：ID + 偏移各 4 字节 = 8 字节；
//   - IMAGE_RESOURCE_DATA_ENTRY：4 个 DWORD = 16 字节；
//   - GRPICONDIR = 6 字节，GRPICONDIRENTRY = 14 字节；
//   - ICO 容器头 6 字节，每个目录项 16 字节。
const (
	resourceDirHeaderSize  = 16
	resourceDirEntrySize   = 8
	resourceDataEntrySize  = 16
	groupIconDirHeaderSize = 6
	groupIconDirEntrySize  = 14
	icoHeaderSize          = 6
	icoDirEntrySize        = 16

	// resourceSubdirFlag 是目录项偏移的最高位：置 1 表示指向子目录而不是数据项。
	resourceSubdirFlag = 0x80000000
	// resourceDirMajorVersion 是资源目录版本号。windres 制品用 4；资源管理器不校验它，
	// 但保持与原版一致能让"重新生成的 .syso"与已提交制品逐字节可比。
	resourceDirMajorVersion = 4
	// icoMaxDimension 是 ICO 目录项能表达的边长上限；目录项只留 1 字节，256 写 0。
	icoMaxDimension = 256
)

// iconImage 是 .ico 里的一张图：宽高为 0 表示 256（ICO 目录项用 1 字节存尺寸，256 存 0）。
type iconImage struct {
	width, height int
	colorCount    int
	planes        int
	bitCount      int
	data          []byte
}

// main 解析参数、读 .ico、按架构生成（或校验）.syso。
func main() {
	// 默认路径按"模块根"算，而不是按当前目录算：这个工具既会从 src/ 下
	// `go run ./cmd/winres`，也会在 CI 里由脚本从仓库根调用，按 cwd 写相对路径必然有一边错。
	root, err := moduleRoot()
	if err != nil {
		fmt.Fprintf(os.Stderr, "失败：%v\n", err)
		os.Exit(1)
	}
	activeProductMeta = loadProductMeta(root)
	icoPath := flag.String("ico", filepath.Join(root, "..", "packaging", "icons", "app.ico"), "源 .ico 路径")
	outDir := flag.String("out", filepath.Join(root, "cmd", "server"), ".syso 输出目录")
	ver := flag.String("version", resolveDefaultVersion(root), "写入 PE RT_VERSION 与清单的版本号（默认读取仓库根目录 VERSION）")
	check := flag.Bool("check", false, "只校验已提交的 .syso 与重新生成的结果是否一致")
	flag.Parse()

	if err := runWithVersion(*icoPath, *outDir, *ver, *check); err != nil {
		fmt.Fprintf(os.Stderr, "失败：%v\n", err)
		os.Exit(1)
	}
}

// moduleRoot 从当前目录向上找 go.mod，返回它所在目录（也就是 src/）。
//
// 找不到就把当前目录当根：这只影响默认参数，不影响核心逻辑。
func moduleRoot() (string, error) {
	dir, err := os.Getwd()
	if err != nil {
		return "", fmt.Errorf("取当前目录：%w", err)
	}
	for {
		if _, statErr := os.Stat(filepath.Join(dir, "go.mod")); statErr == nil {
			return dir, nil
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return ".", nil
		}
		dir = parent
	}
}

// run 是 main 里除参数解析外的全部动作（使用默认版本号），便于现有测试调用。
func run(icoPath, outDir string, checkOnly bool) error {
	return runWithVersion(icoPath, outDir, defaultWinVersion, checkOnly)
}

// runWithVersion 按指定版本号生成或校验两个架构的 .syso。
func runWithVersion(icoPath, outDir, ver string, checkOnly bool) error {
	raw, err := os.ReadFile(icoPath)
	if err != nil {
		return fmt.Errorf("读图标 %s：%w", icoPath, err)
	}
	images, err := parseICO(raw)
	if err != nil {
		return fmt.Errorf("解析 %s：%w", icoPath, err)
	}
	fmt.Printf("图标 %s：%d 张（%s）\n", filepath.Base(icoPath), len(images), describeSizes(images))

	section, relocs, err := buildResourceSectionWithVersion(images, ver)
	if err != nil {
		return err
	}

	mismatch := 0
	for _, a := range archs {
		obj := coffObject(a.machine, a.relocType, section, relocs)
		name := "rsrc_windows_" + a.gosuffix + ".syso"
		path := filepath.Join(outDir, name)
		if checkOnly {
			old, readErr := os.ReadFile(path)
			if readErr != nil {
				return fmt.Errorf("读已提交的 %s：%w", name, readErr)
			}
			if !bytes.Equal(old, obj) {
				mismatch++
				fmt.Printf("  ✗ %s 与重新生成的不一致（磁盘 %d B，重新生成 %d B）\n", name, len(old), len(obj))
				continue
			}
			fmt.Printf("  ✓ %s %d B 一致\n", name, len(obj))
			continue
		}
		if err := os.WriteFile(path, obj, 0o644); err != nil {
			return fmt.Errorf("写 %s：%w", name, err)
		}
		fmt.Printf("  写入 %s %d B（machine=%#04x，重定位 %d 处）\n", name, len(obj), a.machine, len(relocs))
	}
	if mismatch > 0 {
		return errors.New("有 .syso 与源图标不同步，请重新运行 go run ./cmd/winres")
	}
	return nil
}

// describeSizes 把尺寸列表压成"16/24/…/256"这种一行字，便于人一眼核对。
func describeSizes(images []iconImage) string {
	out := ""
	for i, im := range images {
		if i > 0 {
			out += "/"
		}
		w := im.width
		if w == 0 {
			w = icoMaxDimension
		}
		out += fmt.Sprintf("%d", w)
	}
	return out
}

// parseICO 读 ICO 容器（头 + 目录项 + 图像数据），返回每张图的元信息与原始字节。
//
// 不做转码：ICO 里的图可以是 BMP 形式的 DIB，也可以是 PNG（Vista 起支持），
// 两者都能原样放进 RT_ICON 资源，转码只会引入无谓的损失与不确定性。
func parseICO(b []byte) ([]iconImage, error) {
	if len(b) < icoHeaderSize {
		return nil, errors.New("文件太短，不是 ICO")
	}
	if binary.LittleEndian.Uint16(b[0:2]) != 0 || binary.LittleEndian.Uint16(b[2:4]) != 1 {
		return nil, errors.New("不是 ICO 容器（前 4 字节不符）")
	}
	count := int(binary.LittleEndian.Uint16(b[4:6]))
	if count == 0 {
		return nil, errors.New("ICO 里没有任何图像")
	}
	if len(b) < icoHeaderSize+icoDirEntrySize*count {
		return nil, errors.New("ICO 目录被截断")
	}
	images := make([]iconImage, 0, count)
	for i := 0; i < count; i++ {
		e := b[icoHeaderSize+icoDirEntrySize*i : icoHeaderSize+icoDirEntrySize*(i+1)]
		img := iconImage{
			width:      int(e[0]),
			height:     int(e[1]),
			colorCount: int(e[2]),
			planes:     int(binary.LittleEndian.Uint16(e[4:6])),
			bitCount:   int(binary.LittleEndian.Uint16(e[6:8])),
		}
		size := int(binary.LittleEndian.Uint32(e[8:12]))
		offset := int(binary.LittleEndian.Uint32(e[12:16]))
		if size <= 0 || offset < 0 || offset+size > len(b) {
			return nil, fmt.Errorf("第 %d 张图的偏移/长度越界（offset=%d size=%d）", i+1, offset, size)
		}
		img.data = b[offset : offset+size]
		images = append(images, img)
	}
	return images, nil
}

// buildResourceSection 拼出 `.rsrc` 段的内容，并返回所有需要重定位的字段偏移。
//
// 段内布局（偏移都相对段首）：
//
//	根目录 → 类型目录（RT_ICON / RT_GROUP_ICON）→ 名字目录（每个资源一项）
//	→ 数据项（IMAGE_RESOURCE_DATA_ENTRY）→ 数据本体（每张图 + 组图标目录）
//
// 目录项的"指向子目录"标志是最高位 0x80000000，这是 PE 资源树的硬性约定。
func buildResourceSection(images []iconImage) ([]byte, []int, error) {
	return buildResourceSectionWithVersion(images, defaultWinVersion)
}

func buildResourceSectionWithVersion(images []iconImage, ver string) ([]byte, []int, error) {
	if len(images) == 0 {
		return nil, nil, errors.New("没有图像可写入资源")
	}
	blobs := resourceBlobs(images, ver)
	layout := planResourceLayout(len(images), blobs)
	buf := make([]byte, layout.size)
	writeResourceTree(buf, layout, len(images))
	relocs := writeResourceData(buf, layout, blobs)
	return buf, relocs, nil
}

// resourceLayout 记录 .rsrc 段内每个结构/数据的起始偏移。
//
// 资源树里每个指针都依赖前一段的长度，偏移只能在一处算：这里算一次，写入阶段全部
// 引用它。若写入时再按公式重算一遍，任何一次改动都会让两边悄悄错位。
type resourceLayout struct {
	// size 是段总长度（最后一个数据块对齐之后）。
	size int
	// rootDir 是根目录（资源类型目录）起点。
	rootDir int
	// iconTypeDir 是 RT_ICON 类型目录起点。
	iconTypeDir int
	// groupTypeDir 是 RT_GROUP_ICON 类型目录起点。
	groupTypeDir int
	// versionTypeDir 是 RT_VERSION 类型目录起点。
	versionTypeDir int
	// manifestTypeDir 是 RT_MANIFEST 类型目录起点。
	manifestTypeDir int
	// leafDirs 是每个名字目录（语言表）的起点，最后三项依次属于组图标、版本信息与清单。
	leafDirs []int
	// dataEntries 是每个 IMAGE_RESOURCE_DATA_ENTRY 的起点，顺序与 leafDirs 一致。
	dataEntries []int
	// blobOffsets 是每个数据本体的起点，最后一个是组图标目录。
	blobOffsets []int
}

// planResourceLayout 按 PE 资源树的固定顺序排布整段：
// 根目录 → 类型目录 → 名字目录 → 数据项 → 数据本体。
//
// blobs 长度必须是 imageCount+3（最后三项是 GRPICONDIR、VS_VERSIONINFO 与 RT_MANIFEST）；每个数据块之后都按
// DWORD 对齐，因为 PE 资源数据要求 4 字节对齐。
func planResourceLayout(imageCount int, blobs [][]byte) resourceLayout {
	layout := resourceLayout{
		leafDirs:    make([]int, imageCount+3),
		dataEntries: make([]int, imageCount+3),
		blobOffsets: make([]int, imageCount+3),
	}
	off := 0
	layout.rootDir = off
	// 根目录固定四项：RT_ICON(3)、RT_GROUP_ICON(14)、RT_VERSION(16)、RT_MANIFEST(24)，按 ID 升序排列。
	const rootTypeCount = 4
	off += resourceDirHeaderSize + rootTypeCount*resourceDirEntrySize
	layout.iconTypeDir = off
	off += resourceDirHeaderSize + imageCount*resourceDirEntrySize
	layout.groupTypeDir = off
	// RT_GROUP_ICON、RT_VERSION 与 RT_MANIFEST 类型目录各有一项。
	off += resourceDirHeaderSize + resourceDirEntrySize
	layout.versionTypeDir = off
	off += resourceDirHeaderSize + resourceDirEntrySize
	layout.manifestTypeDir = off
	off += resourceDirHeaderSize + resourceDirEntrySize
	for i := range layout.leafDirs {
		layout.leafDirs[i] = off
		// 每个名字目录只有一项：这些资源与语言无关，只挂中性语言。
		off += resourceDirHeaderSize + resourceDirEntrySize
	}
	for i := range layout.dataEntries {
		layout.dataEntries[i] = off
		off += resourceDataEntrySize
	}
	for i, blob := range blobs {
		layout.blobOffsets[i] = off
		off += len(blob)
		off = align4(off)
	}
	layout.size = off
	return layout
}

// resourceBlobs 按资源树里的顺序排列数据本体：每张图标一份，随后是组图标目录、版本信息与清单 XML。
func resourceBlobs(images []iconImage, ver string) [][]byte {
	blobs := make([][]byte, 0, len(images)+3)
	for _, im := range images {
		blobs = append(blobs, im.data)
	}
	return append(blobs, buildGroupIconDir(images), buildVersionInfo(ver), buildManifestXML(ver))
}

// writeResourceTree 写根目录、四个类型目录与每个名字目录。
//
// 目录项里的 target 是"另一个目录的段内偏移"（最高位置 1）或"数据项的段内偏移"；
// 两种目标共用同一个字段，所以 writeDirEntry 必须知道它写的是哪一种。
func writeResourceTree(buf []byte, layout resourceLayout, imageCount int) {
	// 根目录：四个类型项，按 ID 升序（3 < 14 < 16 < 24）。
	const rootTypeCount = 4
	writeDirHeader(buf, layout.rootDir, rootTypeCount)
	writeDirEntry(buf, layout.rootDir+resourceDirHeaderSize, rtIcon, layout.iconTypeDir, true)
	writeDirEntry(buf, layout.rootDir+resourceDirHeaderSize+resourceDirEntrySize, rtGroupIcon, layout.groupTypeDir, true)
	writeDirEntry(buf, layout.rootDir+resourceDirHeaderSize+2*resourceDirEntrySize, rtVersion, layout.versionTypeDir, true)
	writeDirEntry(buf, layout.rootDir+resourceDirHeaderSize+3*resourceDirEntrySize, rtManifest, layout.manifestTypeDir, true)

	// RT_ICON：图像 ID 从 1 开始，与组图标目录里的 nID 一一对应。
	writeDirHeader(buf, layout.iconTypeDir, imageCount)
	for i := 0; i < imageCount; i++ {
		at := layout.iconTypeDir + resourceDirHeaderSize + i*resourceDirEntrySize
		writeDirEntry(buf, at, uint32(i+1), layout.leafDirs[i], true)
	}
	// RT_GROUP_ICON：只有一项，ID 固定 1。
	writeDirHeader(buf, layout.groupTypeDir, 1)
	writeDirEntry(buf, layout.groupTypeDir+resourceDirHeaderSize, 1, layout.leafDirs[imageCount], true)
	// RT_VERSION：只有一项，ID 固定 1（VS_VERSION_INFO）。
	writeDirHeader(buf, layout.versionTypeDir, 1)
	writeDirEntry(buf, layout.versionTypeDir+resourceDirHeaderSize, 1, layout.leafDirs[imageCount+1], true)
	// RT_MANIFEST：只有一项，ID 固定 1（CREATEPROCESS_MANIFEST_RESOURCE_ID）。
	writeDirHeader(buf, layout.manifestTypeDir, 1)
	writeDirEntry(buf, layout.manifestTypeDir+resourceDirHeaderSize, 1, layout.leafDirs[imageCount+2], true)

	// 名字目录：每个资源一项，指向自己的数据项（这里 target 不带最高位）。
	for i, leafOff := range layout.leafDirs {
		writeDirHeader(buf, leafOff, 1)
		writeDirEntry(buf, leafOff+resourceDirHeaderSize, leafResourceID(i, imageCount), layout.dataEntries[i], false)
	}
}

// leafResourceID 返回名字目录项的 ID：图标依次是 1..n，组图标与清单固定 1。
//
// 组图标与清单的 ID 可以和第 1 张图标重名，因为它们位于不同的类型目录下。
func leafResourceID(index, imageCount int) uint32 {
	if index >= imageCount {
		return 1
	}
	return uint32(index + 1)
}

// writeResourceData 填每个 IMAGE_RESOURCE_DATA_ENTRY 并复制数据本体，返回重定位点。
//
// OffsetToData 要的是**最终映像的 RVA**，而 .rsrc 落在哪个 RVA 要等链接才知道：
// 这里先填段内偏移，由 ADDR32NB 重定位在链接期修正，所以每个该字段都要记一笔 relocs。
func writeResourceData(buf []byte, layout resourceLayout, blobs [][]byte) []int {
	le := binary.LittleEndian
	relocs := make([]int, 0, len(blobs))
	for i, dataOff := range layout.dataEntries {
		le.PutUint32(buf[dataOff:], uint32(layout.blobOffsets[i]))
		le.PutUint32(buf[dataOff+4:], uint32(len(blobs[i])))
		le.PutUint32(buf[dataOff+8:], 0)  // CodePage：图标与语言无关
		le.PutUint32(buf[dataOff+12:], 0) // Reserved：规范要求置 0
		relocs = append(relocs, dataOff)
	}
	for i, blob := range blobs {
		copy(buf[layout.blobOffsets[i]:], blob)
	}
	return relocs
}

// writeDirHeader 写 IMAGE_RESOURCE_DIRECTORY 头。
//
// 字段顺序（偏移）：Characteristics 0、TimeDateStamp 4、MajorVersion 8、
// MinorVersion 10、NumberOfNamedEntries 12、NumberOfIDEntries 14。Characteristics
// 在 buf 里本来就是 0，不必写；TimeDateStamp 固定 0 让同样输入产出同样字节。
func writeDirHeader(buf []byte, at, idEntries int) {
	le := binary.LittleEndian
	le.PutUint32(buf[at+4:], 0)
	le.PutUint16(buf[at+8:], resourceDirMajorVersion)
	le.PutUint16(buf[at+10:], 0)
	le.PutUint16(buf[at+12:], 0)
	le.PutUint16(buf[at+14:], uint16(idEntries))
}

// writeDirEntry 写 IMAGE_RESOURCE_DIRECTORY_ENTRY：4 字节 ID + 4 字节偏移/子目录指针。
func writeDirEntry(buf []byte, at int, id uint32, target int, isDir bool) {
	le := binary.LittleEndian
	le.PutUint32(buf[at:], id)
	val := uint32(target)
	if isDir {
		val |= resourceSubdirFlag
	}
	le.PutUint32(buf[at+4:], val)
}

// buildGroupIconDir 生成 RT_GROUP_ICON 的内容（GRPICONDIR + 每张图一行 GRPICONDIRENTRY）。
//
// 这张表是"资源管理器该拿哪几张图、各自多大"的说明书：少了它，exe 只会有一堆无主的
// RT_ICON，图标位置显示空白。
func buildGroupIconDir(images []iconImage) []byte {
	buf := make([]byte, groupIconDirHeaderSize+groupIconDirEntrySize*len(images))
	le := binary.LittleEndian
	le.PutUint16(buf[0:], 0) // idReserved
	le.PutUint16(buf[2:], 1) // idType = 1（图标）
	le.PutUint16(buf[4:], uint16(len(images)))
	for i, im := range images {
		p := groupIconDirHeaderSize + groupIconDirEntrySize*i
		buf[p] = byte(im.width) // 256 在 ICO 里就写 0，这里保持一致
		buf[p+1] = byte(im.height)
		buf[p+2] = byte(im.colorCount)
		buf[p+3] = 0 // bReserved
		le.PutUint16(buf[p+4:], uint16(im.planes))
		le.PutUint16(buf[p+6:], uint16(im.bitCount))
		le.PutUint32(buf[p+8:], uint32(len(im.data)))
		le.PutUint16(buf[p+12:], uint16(i+1)) // nID：对应 RT_ICON 的 ID
	}
	return buf
}

// coffObject 把段内容包成 COFF 目标文件：段头 + 数据 + 重定位 + 段符号（带回一个 aux 段定义）。
func coffObject(machine, relocType uint16, section []byte, relocs []int) []byte {
	const headerSize, sectionHeaderSize, symEntrySize = 20, 40, 18
	dataOff := headerSize + sectionHeaderSize
	relocOff := dataOff + len(section)
	symOff := align4(relocOff + len(relocs)*10)
	symCount := 2 // 段符号 + 它的 aux 段定义
	strOff := symOff + symCount*symEntrySize
	buf := make([]byte, strOff+4) // 末尾 4 字节是空的字符串表（长度字段=0）
	le := binary.LittleEndian

	// COFF 文件头
	le.PutUint16(buf[0:], machine)
	le.PutUint16(buf[2:], 1) // NumberOfSections
	le.PutUint32(buf[4:], 0) // TimeDateStamp
	le.PutUint32(buf[8:], uint32(symOff))
	le.PutUint32(buf[12:], uint32(symCount))
	le.PutUint16(buf[16:], 0) // SizeOfOptionalHeader
	le.PutUint16(buf[18:], 0) // Characteristics

	// 段头
	copy(buf[headerSize:headerSize+8], ".rsrc")
	le.PutUint32(buf[headerSize+8:], uint32(len(section)))  // VirtualSize
	le.PutUint32(buf[headerSize+12:], 0)                    // VirtualAddress
	le.PutUint32(buf[headerSize+16:], uint32(len(section))) // SizeOfRawData
	le.PutUint32(buf[headerSize+20:], uint32(dataOff))      // PointerToRawData
	le.PutUint32(buf[headerSize+24:], uint32(relocOff))     // PointerToRelocations
	le.PutUint32(buf[headerSize+28:], 0)                    // PointerToLinenumbers
	le.PutUint16(buf[headerSize+32:], uint16(len(relocs)))  // NumberOfRelocations
	le.PutUint16(buf[headerSize+34:], 0)                    // NumberOfLinenumbers
	le.PutUint32(buf[headerSize+36:], sectionCharacteristics)

	copy(buf[dataOff:], section)

	// 重定位：全部指向第 0 个符号（段符号），加数为数据项里已写好的段内偏移。
	for i, r := range relocs {
		p := relocOff + i*10
		le.PutUint32(buf[p:], uint32(r))
		le.PutUint32(buf[p+4:], 0)
		le.PutUint16(buf[p+8:], relocType)
	}

	// 段符号（8 字节名字，右补 0；".rsrc" 正好塞得下，不必进字符串表）。
	copy(buf[symOff:symOff+8], ".rsrc")
	le.PutUint32(buf[symOff+8:], 0)  // Value
	le.PutUint16(buf[symOff+12:], 1) // SectionNumber
	le.PutUint16(buf[symOff+14:], 0) // Type
	buf[symOff+16] = 3               // IMAGE_SYM_CLASS_STATIC
	buf[symOff+17] = 1               // NumberOfAuxSymbols

	// aux 段定义：内容要跟段头一致，链接器据此校验。
	aux := symOff + symEntrySize
	le.PutUint32(buf[aux:], uint32(len(section)))  // Length
	le.PutUint16(buf[aux+4:], uint16(len(relocs))) // NumberOfRelocations
	le.PutUint16(buf[aux+6:], 0)                   // NumberOfLinenumbers
	le.PutUint32(buf[aux+8:], 0)                   // CheckSum
	le.PutUint16(buf[aux+12:], 0)                  // Number
	buf[aux+14] = 0                                // Selection：普通段
	return buf
}

// align4 把偏移对齐到 4 字节（PE 资源数据要求 DWORD 对齐）。
func align4(v int) int {
	if v%4 == 0 {
		return v
	}
	return v + 4 - v%4
}
