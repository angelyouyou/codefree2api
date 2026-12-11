// main.go 把 build/icons/app.ico 写进 Windows 可执行文件的资源段，产出 .syso。
//
// 为什么要自己拼字节：Windows 的 exe 文件图标只能来自 PE 的 `.rsrc` 段，而 Go 只认
// "与包放在一起的 `.syso`（COFF 目标文件）"，不认 `.rc`。常规做法是装 windres / rc.exe，
// 本机两者都没有（也没有 mingw 与 Windows SDK），所以这里按 COFF/PE 规范直接生成：
//
//	.ico → RT_ICON + RT_GROUP_ICON 资源树 → 一个 `.rsrc` 段 → COFF 目标文件
//
// 形状对齐 windres 的产物而不是自创：段头 + 一个段符号（含 aux 段定义）+ 数据项里的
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
	"encoding/binary"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
)

// 资源类型 ID（与 WinUser.h 的 RT_ICON / RT_GROUP_ICON 数值一致）。
const (
	rtIcon      = 3
	rtGroupIcon = 14
)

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
	icoPath := flag.String("ico", filepath.Join(root, "..", "build", "icons", "app.ico"), "源 .ico 路径")
	outDir := flag.String("out", filepath.Join(root, "cmd", "server"), ".syso 输出目录")
	check := flag.Bool("check", false, "只校验已提交的 .syso 与重新生成的结果是否一致")
	flag.Parse()

	if err := run(*icoPath, *outDir, *check); err != nil {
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

// run 是 main 里除参数解析外的全部动作，便于出错时统一打印。
func run(icoPath, outDir string, checkOnly bool) error {
	raw, err := os.ReadFile(icoPath)
	if err != nil {
		return fmt.Errorf("读图标 %s：%w", icoPath, err)
	}
	images, err := parseICO(raw)
	if err != nil {
		return fmt.Errorf("解析 %s：%w", icoPath, err)
	}
	fmt.Printf("图标 %s：%d 张（%s）\n", filepath.Base(icoPath), len(images), describeSizes(images))

	section, relocs, err := buildResourceSection(images)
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
			w = 256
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
	if len(b) < 6 {
		return nil, errors.New("文件太短，不是 ICO")
	}
	if binary.LittleEndian.Uint16(b[0:2]) != 0 || binary.LittleEndian.Uint16(b[2:4]) != 1 {
		return nil, errors.New("不是 ICO 容器（前 4 字节不符）")
	}
	count := int(binary.LittleEndian.Uint16(b[4:6]))
	if count == 0 {
		return nil, errors.New("ICO 里没有任何图像")
	}
	if len(b) < 6+16*count {
		return nil, errors.New("ICO 目录被截断")
	}
	images := make([]iconImage, 0, count)
	for i := 0; i < count; i++ {
		e := b[6+16*i : 6+16*(i+1)]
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
	if len(images) == 0 {
		return nil, nil, errors.New("没有图像可写入资源")
	}
	n := len(images)
	groupBlob := buildGroupIconDir(images)

	// 数据本体：先每张图一份，最后是组图标目录（顺序定了偏移才好算）。
	blobs := make([][]byte, 0, n+1)
	for _, im := range images {
		blobs = append(blobs, im.data)
	}
	blobs = append(blobs, groupBlob)

	// 目录/数据项的地址先空着，第二遍再回填——布局只有一处真源，避免两边算错。
	rootDir := 16 + 8*2
	iconTypeDir := 16 + 8*n
	groupTypeDir := 16 + 8*1
	leafDirSize := 16 + 8
	dataEntrySize := 16

	off := 0
	rootOff := off
	off += rootDir
	iconTypeOff := off
	off += iconTypeDir
	groupTypeOff := off
	off += groupTypeDir
	leafOffs := make([]int, n+1)
	for i := range leafOffs {
		leafOffs[i] = off
		off += leafDirSize
	}
	dataOffs := make([]int, n+1)
	for i := range dataOffs {
		dataOffs[i] = off
		off += dataEntrySize
	}
	blobOffs := make([]int, n+1)
	for i, blob := range blobs {
		blobOffs[i] = off
		off += len(blob)
		off = align4(off)
	}

	buf := make([]byte, off)
	le := binary.LittleEndian

	writeDirHeader := func(at, idEntries int) {
		// Characteristics/TimeDateStamp/Major/Minor 再往后是"命名项个数""ID 项个数"。
		le.PutUint32(buf[at+4:], 0)                  // TimeDateStamp：0 让产物可复现
		le.PutUint16(buf[at+8:], 4)                  // MajorVersion
		le.PutUint16(buf[at+10:], 0)                 // MinorVersion
		le.PutUint16(buf[at+12:], 0)                 // NumberOfNamedEntries
		le.PutUint16(buf[at+14:], uint16(idEntries)) // NumberOfIDEntries
	}
	writeEntry := func(at int, id uint32, target int, isDir bool) {
		le.PutUint32(buf[at:], id)
		val := uint32(target)
		if isDir {
			val |= 0x80000000
		}
		le.PutUint32(buf[at+4:], val)
	}

	// 根目录：两个类型项，按 ID 升序（3 < 14）。
	writeDirHeader(rootOff, 2)
	writeEntry(rootOff+16, rtIcon, iconTypeOff, true)
	writeEntry(rootOff+24, rtGroupIcon, groupTypeOff, true)

	// RT_ICON：图像 ID 从 1 开始，与组图标目录里的 nID 对应。
	writeDirHeader(iconTypeOff, n)
	for i := 0; i < n; i++ {
		writeEntry(iconTypeOff+16+8*i, uint32(i+1), leafOffs[i], true)
	}
	// RT_GROUP_ICON：只有一项，ID 1。
	writeDirHeader(groupTypeOff, 1)
	writeEntry(groupTypeOff+16, 1, leafOffs[n], true)

	// 名字目录：每个资源一项，指向自己的数据项。
	leafIDs := make([]uint32, n+1)
	for i := 0; i < n; i++ {
		leafIDs[i] = uint32(i + 1)
	}
	leafIDs[n] = 1
	for i, leafOff := range leafOffs {
		writeDirHeader(leafOff, 1)
		writeEntry(leafOff+16, leafIDs[i], dataOffs[i], false)
	}

	// 数据项：OffsetToData 要的是最终 RVA，这里先填段内偏移，等链接期重定位修正。
	relocs := make([]int, 0, n+1)
	for i, dataOff := range dataOffs {
		le.PutUint32(buf[dataOff:], uint32(blobOffs[i]))
		le.PutUint32(buf[dataOff+4:], uint32(len(blobs[i])))
		le.PutUint32(buf[dataOff+8:], 0) // CodePage：图标与语言无关
		le.PutUint32(buf[dataOff+12:], 0)
		relocs = append(relocs, dataOff)
	}
	for i, blob := range blobs {
		copy(buf[blobOffs[i]:], blob)
	}
	return buf, relocs, nil
}

// buildGroupIconDir 生成 RT_GROUP_ICON 的内容（GRPICONDIR + 每张图一行 GRPICONDIRENTRY）。
//
// 这张表是"资源管理器该拿哪几张图、各自多大"的说明书：少了它，exe 只会有一堆无主的
// RT_ICON，图标位置显示空白。
func buildGroupIconDir(images []iconImage) []byte {
	buf := make([]byte, 6+14*len(images))
	le := binary.LittleEndian
	le.PutUint16(buf[0:], 0) // idReserved
	le.PutUint16(buf[2:], 1) // idType = 1（图标）
	le.PutUint16(buf[4:], uint16(len(images)))
	for i, im := range images {
		p := 6 + 14*i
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
