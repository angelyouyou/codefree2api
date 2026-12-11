// main_test.go 守住"手拼 COFF / PE 资源段"里最容易写错、又最难在运行时发现的部分。
//
// 为什么需要单测：这类字节级代码错了不会 panic，只会让资源管理器显示空白图标或在大图标
// 视图里画成乱码，而 `go build` 依然成功。端到端证据由 `scripts/check-exe-icon.py` 提供
// （它另外实现一份 PE 解析器去读链接后的 exe）；这里保证生成器自身的布局、重定位位置、
// COFF 头字段不漂。
package main

import (
	"bytes"
	"encoding/binary"
	"os"
	"path/filepath"
	"testing"
)

// appIconPath 返回源图标的绝对路径：测试的工作目录是包目录，不能按 cwd 拼相对路径。
func appIconPath(t *testing.T) string {
	t.Helper()
	root, err := moduleRoot()
	if err != nil {
		t.Fatalf("定位模块根失败：%v", err)
	}
	return filepath.Join(root, "..", "build", "icons", "app.ico")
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
		// ICO 目录项用 1 字节存边长，256 存 0——这里按"0 即 256"比较。
		w, h := im.width, im.height
		if w == 0 {
			w = 256
		}
		if h == 0 {
			h = 256
		}
		if w != want[i] || h != want[i] {
			t.Errorf("第 %d 张应为 %d×%d，实际 %d×%d", i+1, want[i], want[i], w, h)
		}
		if len(im.data) == 0 {
			t.Errorf("第 %d 张图像数据为空", i+1)
		}
		// 32 位 PNG 是目前唯一的写入口径：位深不对说明图标生成链路被改过。
		if im.bitCount != 32 {
			t.Errorf("第 %d 张位深应为 32，实际 %d", i+1, im.bitCount)
		}
	}
	// 256 那张必须是 PNG（ICO 里 256 只能用 PNG，BMP 形式放不下）。
	if !bytes.HasPrefix(images[len(images)-1].data, []byte("\x89PNG\r\n\x1a\n")) {
		t.Error("256 那张应当是 PNG 编码")
	}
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
	le := binary.LittleEndian

	// 根目录：2 个 ID 项，分别指向 RT_ICON(3) 与 RT_GROUP_ICON(14)。
	if got := le.Uint16(section[12:]); got != 0 {
		t.Errorf("根目录命名项应为 0，实际 %d", got)
	}
	if got := le.Uint16(section[14:]); got != 2 {
		t.Errorf("根目录 ID 项应为 2，实际 %d", got)
	}
	if got := le.Uint32(section[16:]); got != rtIcon {
		t.Errorf("第一项类型应为 %d，实际 %d", rtIcon, got)
	}
	if got := le.Uint32(section[24:]); got != rtGroupIcon {
		t.Errorf("第二项类型应为 %d，实际 %d", rtGroupIcon, got)
	}
	iconTypeOff := int(le.Uint32(section[20:]) & 0x7FFFFFFF)
	groupTypeOff := int(le.Uint32(section[28:]) & 0x7FFFFFFF)

	// RT_ICON 目录：每张图一项。
	if got := le.Uint16(section[iconTypeOff+14:]); got != uint16(len(images)) {
		t.Errorf("RT_ICON 目录项应为 %d，实际 %d", len(images), got)
	}
	// RT_GROUP_ICON 目录：只有一项。
	if got := le.Uint16(section[groupTypeOff+14:]); got != 1 {
		t.Errorf("RT_GROUP_ICON 目录项应为 1，实际 %d", got)
	}

	// 每个名字目录只有 1 个语言项，并且指向数据项。
	dataEntryOffs := make([]int, 0, len(images)+1)
	for i := 0; i <= len(images); i++ {
		typOff := iconTypeOff
		idx := i
		if i == len(images) {
			typOff = groupTypeOff
			idx = 0
		}
		leafOff := int(le.Uint32(section[typOff+16+8*idx+4:]) & 0x7FFFFFFF)
		if got := le.Uint16(section[leafOff+14:]); got != 1 {
			t.Fatalf("第 %d 个名字目录的项数应为 1，实际 %d", i+1, got)
		}
		dataEntryOffs = append(dataEntryOffs, int(le.Uint32(section[leafOff+20:])))
	}

	// 数据项：长度字段与源数据一致；OffsetToData 指向段内偏移且落在段内。
	for i, off := range dataEntryOffs {
		wantLen := 0
		if i < len(images) {
			wantLen = len(images[i].data)
		} else {
			wantLen = 6 + 14*len(images) // GRPICONDIR
		}
		if got := int(le.Uint32(section[off+4:])); got != wantLen {
			t.Errorf("第 %d 个数据项长度应为 %d，实际 %d", i+1, wantLen, got)
		}
		if rva := int(le.Uint32(section[off:])); rva <= 0 || rva >= len(section) {
			t.Errorf("第 %d 个数据项偏移 %d 越界（段长 %d）", i+1, rva, len(section))
		}
	}

	// 重定位：每个数据项一处，升序、4 字节对齐。
	if len(relocs) != len(images)+1 {
		t.Fatalf("重定位应有 %d 处，实际 %d", len(images)+1, len(relocs))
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

	// 组图标目录内容：reserved=0、type=1、count、nID 从 1 递增。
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

	// 段长度按 4 字节对齐（PE 资源数据要求 DWORD 对齐）。
	if len(section)%4 != 0 {
		t.Errorf("段长度 %d 未按 4 字节对齐", len(section))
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
		nrel := int(le.Uint16(obj[52:]))
		if nrel != len(relocs) {
			t.Fatalf("%s：重定位数应为 %d，实际 %d", a.gosuffix, len(relocs), nrel)
		}
		relocOff := int(le.Uint32(obj[44:]))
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
		// 可复现：同一输入必须逐字节相同。
		if again := coffObject(a.machine, a.relocType, section, relocs); !bytes.Equal(obj, again) {
			t.Errorf("%s：两次生成结果不一致", a.gosuffix)
		}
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
