// main_test.go 守住"手拼 COFF / PE 资源段"里最容易写错、又最难在运行时发现的部分。
//
// 为什么需要单测：这类字节级代码错了不会 panic，只会让资源管理器显示空白图标或在大图标
// 视图里画成乱码，而 `go build` 依然成功。端到端证据由 `scripts/gates/check-exe-icon.py` 提供
// （它另外实现一份 PE 解析器去读链接后的 exe）；这里保证生成器自身的布局、重定位位置、
// COFF 头字段不漂。
package main

import (
	"bytes"
	"codefree2api/internal/testutil"
	"encoding/binary"
	"os"
	"path/filepath"
	"testing"
)

// appIconPath 返回源图标的绝对路径：测试的工作目录是包目录，不能按 cwd 拼相对路径。
func appIconPath(t *testing.T) string {
	t.Helper()
	return testutil.RepoPath(t, "packaging/icons/app.ico")
}

// TestParseICOAppIcon 用真实图标做一次解析：尺寸序列与 ICO 目录里的元信息必须对上。
func TestParseICOAppIcon(t *testing.T) {
	raw, err := os.ReadFile(appIconPath(t))
	if err != nil {
		t.Fatalf("读 app.ico：%v", err)
	}
	images, err := parseICO(raw)
	if err != nil {
		t.Fatalf("parseICO：%v", err)
	}
	want := []int{16, 24, 32, 48, 64, 128, 256}
	if len(images) != len(want) {
		t.Fatalf("图像数应为 %d，实际 %d", len(want), len(images))
	}
	for i, im := range images {
		assertAppIconImage(t, i, im, want[i])
	}
	// 256 那张必须是 PNG（ICO 里 256 只能用 PNG，BMP 形式放不下）。
	if !bytes.HasPrefix(images[len(images)-1].data, []byte("\x89PNG\r\n\x1a\n")) {
		t.Error("256 那张应当是 PNG 编码")
	}
}

// assertAppIconImage 核对单张图标的尺寸、数据与位深。
func assertAppIconImage(t *testing.T, index int, im iconImage, wantDim int) {
	t.Helper()
	// ICO 目录项用 1 字节存边长，256 存 0——这里按"0 即 256"比较。
	w, h := icoDimension(im.width), icoDimension(im.height)
	if w != wantDim || h != wantDim {
		t.Errorf("第 %d 张应为 %d×%d，实际 %d×%d", index+1, wantDim, wantDim, w, h)
	}
	if len(im.data) == 0 {
		t.Errorf("第 %d 张图像数据为空", index+1)
	}
	// 32 位 PNG 是目前唯一的写入口径：位深不对说明图标生成链路被改过。
	if im.bitCount != 32 {
		t.Errorf("第 %d 张位深应为 32，实际 %d", index+1, im.bitCount)
	}
}

// icoDimension 把 ICO 目录项里表示 256 的 0 还原成实际边长。
func icoDimension(v int) int {
	if v == 0 {
		return icoMaxDimension
	}
	return v
}

// TestParseICORejectsBadInput 覆盖坏输入：误传 .png 或截断文件时要报错而不是产出空资源。
func TestParseICORejectsBadInput(t *testing.T) {
	cases := map[string][]byte{
		"太短":    {0, 0, 1},
		"非 ICO": []byte("\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR"),
		"零图像":   {0, 0, 1, 0, 0, 0},
	}
	for name, raw := range cases {
		if _, err := parseICO(raw); err == nil {
			t.Errorf("%s：应当报错", name)
		}
	}
	// 目录说 1 张，但数据偏移越界。
	bad := make([]byte, 6+16)
	binary.LittleEndian.PutUint16(bad[2:], 1)
	binary.LittleEndian.PutUint16(bad[4:], 1)
	binary.LittleEndian.PutUint32(bad[6+8:], 100)   // size
	binary.LittleEndian.PutUint32(bad[6+12:], 5000) // offset
	if _, err := parseICO(bad); err == nil {
		t.Error("偏移越界：应当报错")
	}
}

// fakeImages 造两张小图，避免单测依赖真实图标的具体尺寸。
func fakeImages() []iconImage {
	return []iconImage{
		{width: 16, height: 16, planes: 1, bitCount: 32, data: bytes.Repeat([]byte{0xA1}, 40)},
		{width: 32, height: 32, planes: 1, bitCount: 32, data: bytes.Repeat([]byte{0xB2}, 96)},
	}
}

// TestBuildResourceSectionLayout 逐项核对资源树：根目录两项、类型目录项数、数据项长度、
// 组图标目录里的 ID 序列、重定位数量与对齐。
func TestBuildResourceSectionLayout(t *testing.T) {
	images := fakeImages()
	section, relocs, err := buildResourceSection(images)
	if err != nil {
		t.Fatalf("buildResourceSection：%v", err)
	}
	iconTypeOff, groupTypeOff, versionTypeOff, manifestTypeOff := assertResourceRoot(t, section)
	dataEntryOffs := assertResourceLeafEntries(t, section, iconTypeOff, groupTypeOff, versionTypeOff, manifestTypeOff, len(images))
	assertResourceDataEntries(t, section, dataEntryOffs, images)
	assertResourceRelocations(t, relocs, dataEntryOffs, len(images))
	assertGroupIconDirectory(t, section, dataEntryOffs, images)
	assertVersionResource(t, section, dataEntryOffs, len(images))
	assertManifestResource(t, section, dataEntryOffs, len(images))

	// 段长度按 4 字节对齐（PE 资源数据要求 DWORD 对齐）。
	if len(section)%4 != 0 {
		t.Errorf("段长度 %d 未按 4 字节对齐", len(section))
	}
}

// assertVersionResource 验证 RT_VERSION（VS_VERSIONINFO）包含合法签名与 defaultWinVersion 版本号。
func assertVersionResource(t *testing.T, section []byte, dataEntryOffs []int, imageCount int) {
	t.Helper()
	le := binary.LittleEndian
	ent := dataEntryOffs[imageCount+1]
	rva := int(le.Uint32(section[ent:]))
	size := int(le.Uint32(section[ent+4:]))
	got := section[rva : rva+size]
	if size < 92 || le.Uint32(got[40:]) != vsSignature {
		t.Fatalf("RT_VERSION 缺少 VS_FIXEDFILEINFO 签名（size=%d）", size)
	}
	q := parseVersionQuad(defaultWinVersion)
	wantMS := uint32(q[0])<<16 | uint32(q[1])
	wantLS := uint32(q[2])<<16 | uint32(q[3])
	if le.Uint32(got[48:]) != wantMS || le.Uint32(got[52:]) != wantLS {
		t.Fatalf("RT_VERSION 默认版本号应为 %s，实际 MS=%#x LS=%#x", defaultWinVersion, le.Uint32(got[48:]), le.Uint32(got[52:]))
	}
}

// assertManifestResource 验证 RT_MANIFEST 数据本体包含 PerMonitorV2 高 DPI 声明。
func assertManifestResource(t *testing.T, section []byte, dataEntryOffs []int, imageCount int) {
	t.Helper()
	le := binary.LittleEndian
	ent := dataEntryOffs[imageCount+2]
	rva := int(le.Uint32(section[ent:]))
	size := int(le.Uint32(section[ent+4:]))
	got := section[rva : rva+size]
	if !bytes.Equal(got, appManifestXML) || !bytes.Contains(got, []byte("PerMonitorV2")) {
		t.Fatalf("RT_MANIFEST 内容异常，未包含预期 PerMonitorV2 清单")
	}
}

// assertResourceRoot 核对资源根目录，并返回四个类型目录在段内的偏移。
// 根目录：4 个 ID 项，分别指向 RT_ICON(3)、RT_GROUP_ICON(14)、RT_VERSION(16) 与 RT_MANIFEST(24)。
func assertResourceRoot(t *testing.T, section []byte) (iconTypeOff, groupTypeOff, versionTypeOff, manifestTypeOff int) {
	t.Helper()
	le := binary.LittleEndian
	if got := le.Uint16(section[12:]); got != 0 {
		t.Errorf("根目录命名项应为 0，实际 %d", got)
	}
	if got := le.Uint16(section[14:]); got != 4 {
		t.Errorf("根目录 ID 项应为 4，实际 %d", got)
	}
	if got := le.Uint32(section[16:]); got != rtIcon {
		t.Errorf("第一项类型应为 %d，实际 %d", rtIcon, got)
	}
	if got := le.Uint32(section[24:]); got != rtGroupIcon {
		t.Errorf("第二项类型应为 %d，实际 %d", rtGroupIcon, got)
	}
	if got := le.Uint32(section[32:]); got != rtVersion {
		t.Errorf("第三项类型应为 %d，实际 %d", rtVersion, got)
	}
	if got := le.Uint32(section[40:]); got != rtManifest {
		t.Errorf("第四项类型应为 %d，实际 %d", rtManifest, got)
	}
	return int(le.Uint32(section[20:]) & 0x7FFFFFFF), int(le.Uint32(section[28:]) & 0x7FFFFFFF), int(le.Uint32(section[36:]) & 0x7FFFFFFF), int(le.Uint32(section[44:]) & 0x7FFFFFFF)
}

// assertResourceLeafEntries 核对类型目录项数、每个名字目录的语言项，并返回全部数据项偏移。
func assertResourceLeafEntries(t *testing.T, section []byte, iconTypeOff, groupTypeOff, versionTypeOff, manifestTypeOff, imageCount int) []int {
	t.Helper()
	le := binary.LittleEndian
	// RT_ICON 目录：每张图一项。
	if got := le.Uint16(section[iconTypeOff+14:]); got != uint16(imageCount) {
		t.Errorf("RT_ICON 目录项应为 %d，实际 %d", imageCount, got)
	}
	// RT_GROUP_ICON 目录：只有一项。
	if got := le.Uint16(section[groupTypeOff+14:]); got != 1 {
		t.Errorf("RT_GROUP_ICON 目录项应为 1，实际 %d", got)
	}
	// RT_VERSION 目录：只有一项。
	if got := le.Uint16(section[versionTypeOff+14:]); got != 1 {
		t.Errorf("RT_VERSION 目录项应为 1，实际 %d", got)
	}
	// RT_MANIFEST 目录：只有一项。
	if got := le.Uint16(section[manifestTypeOff+14:]); got != 1 {
		t.Errorf("RT_MANIFEST 目录项应为 1，实际 %d", got)
	}

	// 每个名字目录只有 1 个语言项，并且指向数据项。
	dataEntryOffs := make([]int, 0, imageCount+3)
	for i := 0; i < imageCount+3; i++ {
		typOff := iconTypeOff
		idx := i
		if i == imageCount {
			typOff = groupTypeOff
			idx = 0
		} else if i == imageCount+1 {
			typOff = versionTypeOff
			idx = 0
		} else if i == imageCount+2 {
			typOff = manifestTypeOff
			idx = 0
		}
		leafOff := int(le.Uint32(section[typOff+16+8*idx+4:]) & 0x7FFFFFFF)
		if got := le.Uint16(section[leafOff+14:]); got != 1 {
			t.Fatalf("第 %d 个名字目录的项数应为 1，实际 %d", i+1, got)
		}
		dataEntryOffs = append(dataEntryOffs, int(le.Uint32(section[leafOff+20:])))
	}
	return dataEntryOffs
}

// assertResourceDataEntries 核对每个数据项的长度字段与 OffsetToData 是否落在段内。
// 数据项：长度字段与源数据一致；OffsetToData 指向段内偏移且落在段内。
func assertResourceDataEntries(t *testing.T, section []byte, dataEntryOffs []int, images []iconImage) {
	t.Helper()
	le := binary.LittleEndian
	for i, off := range dataEntryOffs {
		wantLen := 6 + 14*len(images) // GRPICONDIR
		if i < len(images) {
			wantLen = len(images[i].data)
		} else if i == len(images)+1 {
			wantLen = len(buildVersionInfo(defaultWinVersion))
		} else if i == len(images)+2 {
			wantLen = len(appManifestXML)
		}
		if got := int(le.Uint32(section[off+4:])); got != wantLen {
			t.Errorf("第 %d 个数据项长度应为 %d，实际 %d", i+1, wantLen, got)
		}
		if rva := int(le.Uint32(section[off:])); rva <= 0 || rva >= len(section) {
			t.Errorf("第 %d 个数据项偏移 %d 越界（段长 %d）", i+1, rva, len(section))
		}
	}
}

// assertResourceRelocations 核对重定位数量、4 字节对齐、严格递增且逐项落在数据项上。
// 重定位：每个数据项一处，升序、4 字节对齐。
func assertResourceRelocations(t *testing.T, relocs, dataEntryOffs []int, imageCount int) {
	t.Helper()
	if len(relocs) != imageCount+3 {
		t.Fatalf("重定位应有 %d 处，实际 %d", imageCount+3, len(relocs))
	}
	for i, r := range relocs {
		if r%4 != 0 {
			t.Errorf("第 %d 处重定位偏移 %d 未按 4 字节对齐", i+1, r)
		}
		if i > 0 && relocs[i-1] >= r {
			t.Errorf("重定位偏移应严格递增：%d 之后是 %d", relocs[i-1], r)
		}
		if r != dataEntryOffs[i] {
			t.Errorf("第 %d 处重定位应落在数据项 %d 上，实际 %d", i+1, dataEntryOffs[i], r)
		}
	}
}

// assertGroupIconDirectory 核对组图标目录内容：reserved=0、type=1、count、nID 从 1 递增。
func assertGroupIconDirectory(t *testing.T, section []byte, dataEntryOffs []int, images []iconImage) {
	t.Helper()
	le := binary.LittleEndian
	groupOff := int(le.Uint32(section[dataEntryOffs[len(images)]:]))
	groupLen := int(le.Uint32(section[dataEntryOffs[len(images)]+4:]))
	group := section[groupOff : groupOff+groupLen]
	if le.Uint16(group[0:]) != 0 || le.Uint16(group[2:]) != 1 {
		t.Errorf("GRPICONDIR 头应为 (0,1)，实际 (%d,%d)", le.Uint16(group[0:]), le.Uint16(group[2:]))
	}
	if got := le.Uint16(group[4:]); got != uint16(len(images)) {
		t.Errorf("GRPICONDIR 张数应为 %d，实际 %d", len(images), got)
	}
	for i := range images {
		p := 6 + 14*i
		if got := le.Uint16(group[p+12:]); got != uint16(i+1) {
			t.Errorf("第 %d 项的 nID 应为 %d，实际 %d", i+1, i+1, got)
		}
		if got := int(le.Uint32(group[p+8:])); got != len(images[i].data) {
			t.Errorf("第 %d 项的字节数应为 %d，实际 %d", i+1, len(images[i].data), got)
		}
	}
}

// TestCoffObjectHeader 核对 COFF 头/段头/符号表/重定位类型这些"链接器要读"的字段。
func TestCoffObjectHeader(t *testing.T) {
	images := fakeImages()
	section, relocs, err := buildResourceSection(images)
	if err != nil {
		t.Fatalf("buildResourceSection：%v", err)
	}
	for _, a := range archs {
		obj := coffObject(a.machine, a.relocType, section, relocs)
		assertCoffFileHeader(t, a, obj)
		nrel, relocOff := assertCoffSectionHeader(t, a, obj, section, relocs)
		assertCoffRelocations(t, a, obj, relocs, relocOff, nrel)
		assertCoffSymbol(t, a, obj, section)
		// 可复现：同一输入必须逐字节相同。
		if again := coffObject(a.machine, a.relocType, section, relocs); !bytes.Equal(obj, again) {
			t.Errorf("%s：两次生成结果不一致", a.gosuffix)
		}
	}
}

// assertCoffFileHeader 核对 COFF 文件头的机器类型、段数、时间戳与符号数。
func assertCoffFileHeader(t *testing.T, a arch, obj []byte) {
	t.Helper()
	le := binary.LittleEndian
	if got := le.Uint16(obj[0:]); got != a.machine {
		t.Errorf("%s：Machine 应为 %#04x，实际 %#04x", a.gosuffix, a.machine, got)
	}
	if got := le.Uint16(obj[2:]); got != 1 {
		t.Errorf("%s：段数应为 1，实际 %d", a.gosuffix, got)
	}
	if got := le.Uint32(obj[4:]); got != 0 {
		t.Errorf("%s：TimeDateStamp 应为 0（可复现），实际 %d", a.gosuffix, got)
	}
	if got := le.Uint32(obj[12:]); got != 2 {
		t.Errorf("%s：符号数应为 2（段符号 + aux），实际 %d", a.gosuffix, got)
	}
}

// assertCoffSectionHeader 核对 .rsrc 段头字段，返回重定位数与重定位表偏移。
func assertCoffSectionHeader(t *testing.T, a arch, obj, section []byte, relocs []int) (nrel, relocOff int) {
	t.Helper()
	le := binary.LittleEndian
	// 段头
	if got := string(bytes.TrimRight(obj[20:28], "\x00")); got != ".rsrc" {
		t.Errorf("%s：段名应为 .rsrc，实际 %q", a.gosuffix, got)
	}
	if got := int(le.Uint32(obj[36:])); got != len(section) {
		t.Errorf("%s：SizeOfRawData 应为 %d，实际 %d", a.gosuffix, len(section), got)
	}
	if got := le.Uint32(obj[56:]); got != sectionCharacteristics {
		t.Errorf("%s：段特性应为 %#x，实际 %#x", a.gosuffix, sectionCharacteristics, got)
	}
	nrel = int(le.Uint16(obj[52:]))
	if nrel != len(relocs) {
		t.Fatalf("%s：重定位数应为 %d，实际 %d", a.gosuffix, len(relocs), nrel)
	}
	return nrel, int(le.Uint32(obj[44:]))
}

// assertCoffRelocations 逐条核对重定位的偏移、符号索引与架构相关类型。
func assertCoffRelocations(t *testing.T, a arch, obj []byte, relocs []int, relocOff, nrel int) {
	t.Helper()
	le := binary.LittleEndian
	for i := 0; i < nrel; i++ {
		p := relocOff + i*10
		if got := int(le.Uint32(obj[p:])); got != relocs[i] {
			t.Errorf("%s：第 %d 处重定位偏移应为 %d，实际 %d", a.gosuffix, i+1, relocs[i], got)
		}
		if got := le.Uint32(obj[p+4:]); got != 0 {
			t.Errorf("%s：第 %d 处重定位应指向段符号（索引 0），实际 %d", a.gosuffix, i+1, got)
		}
		if got := le.Uint16(obj[p+8:]); got != a.relocType {
			t.Errorf("%s：第 %d 处重定位类型应为 %#x，实际 %#x", a.gosuffix, i+1, a.relocType, got)
		}
	}
}

// assertCoffSymbol 核对段符号（名字、段号、STATIC + aux）以及 aux 里的段长度。
func assertCoffSymbol(t *testing.T, a arch, obj, section []byte) {
	t.Helper()
	le := binary.LittleEndian
	// 段符号
	symOff := int(le.Uint32(obj[8:]))
	if got := string(bytes.TrimRight(obj[symOff:symOff+8], "\x00")); got != ".rsrc" {
		t.Errorf("%s：符号名应为 .rsrc，实际 %q", a.gosuffix, got)
	}
	if got := le.Uint16(obj[symOff+12:]); got != 1 {
		t.Errorf("%s：符号所在段号应为 1，实际 %d", a.gosuffix, got)
	}
	if obj[symOff+16] != 3 || obj[symOff+17] != 1 {
		t.Errorf("%s：符号应为 STATIC 且带 1 个 aux（实际 class=%d aux=%d）", a.gosuffix, obj[symOff+16], obj[symOff+17])
	}
	// aux 段定义里的 Length 必须等于段长度。
	aux := symOff + 18
	if got := int(le.Uint32(obj[aux:])); got != len(section) {
		t.Errorf("%s：aux.Length 应为 %d，实际 %d", a.gosuffix, len(section), got)
	}
}

// TestAlign4 覆盖对齐函数（资源数据与符号表都依赖它）。
func TestAlign4(t *testing.T) {
	cases := map[int]int{0: 0, 1: 4, 3: 4, 4: 4, 5: 8, 22276: 22276, 22277: 22280}
	for in, want := range cases {
		if got := align4(in); got != want {
			t.Errorf("align4(%d) 应为 %d，实际 %d", in, want, got)
		}
	}
}

// TestRunCheckDetectsStale 校验 `-check` 真的会因为 .syso 与图标不同步而失败（CI 依赖这点）。
func TestRunCheckDetectsStale(t *testing.T) {
	dir := t.TempDir()
	ico := filepath.Join(dir, "a.ico")
	if err := os.WriteFile(ico, minimalICO(), 0o644); err != nil {
		t.Fatalf("写临时 ico：%v", err)
	}
	// 先正常生成一遍：应当通过。
	if err := run(ico, dir, false); err != nil {
		t.Fatalf("首次生成：%v", err)
	}
	if err := run(ico, dir, true); err != nil {
		t.Fatalf("刚生成完就校验，应当一致：%v", err)
	}
	// 改一个字节模拟"改了图没重新生成"：校验必须失败。
	path := filepath.Join(dir, "rsrc_windows_amd64.syso")
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("读 syso：%v", err)
	}
	raw[len(raw)-1] ^= 0xFF
	if err := os.WriteFile(path, raw, 0o644); err != nil {
		t.Fatalf("写回 syso：%v", err)
	}
	if err := run(ico, dir, true); err == nil {
		t.Error("被改坏的 .syso 应当校验失败")
	}
}

// minimalICO 造一个只有一个 1×1 位图的合法 ICO（校验逻辑不关心图像内容）。
func minimalICO() []byte {
	img := bytes.Repeat([]byte{0x00}, 48) // 任意非空数据
	ico := make([]byte, 6+16+len(img))
	binary.LittleEndian.PutUint16(ico[2:], 1) // type=icon
	binary.LittleEndian.PutUint16(ico[4:], 1) // count=1
	e := 6
	ico[e] = 1                                   // width
	ico[e+1] = 1                                 // height
	binary.LittleEndian.PutUint16(ico[e+4:], 1)  // planes
	binary.LittleEndian.PutUint16(ico[e+6:], 32) // bitcount
	binary.LittleEndian.PutUint32(ico[e+8:], uint32(len(img)))
	binary.LittleEndian.PutUint32(ico[e+12:], uint32(6+16))
	copy(ico[6+16:], img)
	return ico
}

// TestRunMissingIcoAndZeroSize 覆盖缺失 ico 报错与 256px（0 字节编码）尺寸描述。
func TestRunMissingIcoAndZeroSize(t *testing.T) {
	if err := run(filepath.Join(t.TempDir(), "missing.ico"), t.TempDir(), false); err == nil {
		t.Fatal("缺失 ico 文件应报错")
	}
	if got := describeSizes([]iconImage{{width: 0, height: 0}}); got != "256" {
		t.Fatalf("0 尺寸应描述为 256，实际 %q", got)
	}
}

// TestResolveDefaultVersion 覆盖根目录 VERSION 读取与回退路径。
func TestResolveDefaultVersion(t *testing.T) {
	if root, err := moduleRoot(); err != nil || root == "" {
		t.Fatalf("moduleRoot() 失败: root=%q err=%v", root, err)
	}
	tmpRepo := t.TempDir()
	modDir := filepath.Join(tmpRepo, "src")
	if err := os.MkdirAll(modDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if got := resolveDefaultVersion(modDir); got != defaultWinVersion {
		t.Fatalf("缺失 VERSION 应回退 %q，实际 %q", defaultWinVersion, got)
	}
	verPath := filepath.Join(tmpRepo, "VERSION")
	if err := os.WriteFile(verPath, []byte("   \n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := resolveDefaultVersion(modDir); got != defaultWinVersion {
		t.Fatalf("空 VERSION 应回退 %q，实际 %q", defaultWinVersion, got)
	}
	if err := os.WriteFile(verPath, []byte("v1.2.3.4\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := resolveDefaultVersion(modDir); got != "1.2.3.4" {
		t.Fatalf("应去掉 v 前缀，实际 %q", got)
	}
}

// TestLoadProductMetaAndManifest 覆盖 product.json 读取、回退与清单版本替换。
func TestLoadProductMetaAndManifest(t *testing.T) {
	tmpRepo := t.TempDir()
	modDir := filepath.Join(tmpRepo, "src")
	_ = os.MkdirAll(filepath.Join(tmpRepo, "packaging"), 0o755)
	_ = os.MkdirAll(modDir, 0o755)

	if got := loadProductMeta(modDir); got != defaultProductMeta() {
		t.Fatalf("缺失 product.json 应返回默认值，实际 %+v", got)
	}
	prodPath := filepath.Join(tmpRepo, "packaging", "product.json")
	_ = os.WriteFile(prodPath, []byte("{bad json"), 0o644)
	if got := loadProductMeta(modDir); got != defaultProductMeta() {
		t.Fatalf("损坏 product.json 应返回默认值，实际 %+v", got)
	}
	_ = os.WriteFile(prodPath, []byte(`{"display_name":"Custom App","product_id":"CustomApp","binary_name":"custom-bin","copyright_year":"2027"}`), 0o644)
	gotMeta := loadProductMeta(modDir)
	if gotMeta.DisplayName != "Custom App" || gotMeta.BinaryName != "custom-bin" || gotMeta.CopyrightYear != "2027" {
		t.Fatalf("product.json 解析异常: %+v", gotMeta)
	}
	if len(buildVersionInfoWithMeta(" ", gotMeta)) == 0 || len(buildStringFileInfo(defaultWinVersion)) == 0 {
		t.Fatal("buildVersionInfoWithMeta/buildStringFileInfo 不应返回空切片")
	}
	if !bytes.Contains(buildManifestXML("v2.3.4"), []byte(`version="2.3.4.0"`)) {
		t.Fatal("buildManifestXML 应把 3 段版本补齐为 4 段")
	}
}
