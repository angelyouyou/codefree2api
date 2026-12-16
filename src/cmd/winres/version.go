// version.go 构造 PE RT_VERSION（VS_VERSIONINFO）二进制资源，使 Windows 属性→详细信息可见版本号与产品信息。
package main

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"unicode/utf16"

	"codefree2api/internal/product"
)

const (
	defaultWinVersion = "0.0.1.11"

	vsFixedFileInfoSize = 52
	vsSignature         = 0xFEEF04BD
	vsStrucVersion      = 0x00010000
	vsFileFlagsMask     = 0x0000003F
	vsFileOSNTWin32     = 0x00040004
	vsFileTypeApp       = 0x00000001
)

// resolveDefaultVersion 优先从仓库根目录 VERSION 读取版本号，找不到时回退到 defaultWinVersion。
func resolveDefaultVersion(moduleRootDir string) string {
	raw, err := os.ReadFile(filepath.Join(moduleRootDir, "..", "VERSION"))
	if err != nil {
		return defaultWinVersion
	}
	if ver := strings.TrimSpace(strings.TrimPrefix(string(raw), "v")); ver != "" {
		return ver
	}
	return defaultWinVersion
}

// buildManifestXML 把清单里的 assemblyIdentity 版本号同步为指定版本（4 段数字）。
func buildManifestXML(ver string) []byte {
	q := parseVersionQuad(strings.TrimSpace(strings.TrimPrefix(ver, "v")))
	target := fmt.Sprintf("%d.%d.%d.%d", q[0], q[1], q[2], q[3])
	const prefix = `<assemblyIdentity version="`
	start := bytes.Index(appManifestXML, []byte(prefix))
	if start < 0 {
		return appManifestXML
	}
	start += len(prefix)
	end := bytes.IndexByte(appManifestXML[start:], '"')
	if end < 0 {
		return appManifestXML
	}
	out := make([]byte, 0, len(appManifestXML)+len(target))
	out = append(out, appManifestXML[:start]...)
	out = append(out, target...)
	out = append(out, appManifestXML[start+end:]...)
	return out
}

// productMeta 保存来自 packaging/product.json 的产品元数据，避免在源码中重复硬编码。
type productMeta struct {
	DisplayName   string `json:"display_name"`
	ProductID     string `json:"product_id"`
	BinaryName    string `json:"binary_name"`
	CopyrightYear string `json:"copyright_year"`
}

func defaultProductMeta() productMeta {
	return productMeta{
		DisplayName:   product.DisplayName,
		ProductID:     product.ProductID,
		BinaryName:    product.BinaryName,
		CopyrightYear: product.CopyrightYear,
	}
}

func loadProductMeta(moduleRootDir string) productMeta {
	meta := defaultProductMeta()
	raw, err := os.ReadFile(filepath.Join(moduleRootDir, "..", "packaging", "product.json"))
	if err != nil {
		return meta
	}
	var parsed productMeta
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return meta
	}
	if parsed.DisplayName != "" {
		meta.DisplayName = parsed.DisplayName
	}
	if parsed.ProductID != "" {
		meta.ProductID = parsed.ProductID
	}
	if parsed.BinaryName != "" {
		meta.BinaryName = parsed.BinaryName
	}
	if parsed.CopyrightYear != "" {
		meta.CopyrightYear = parsed.CopyrightYear
	}
	return meta
}

var activeProductMeta = defaultProductMeta()

// buildVersionInfo 生成完整的 VS_VERSIONINFO 二进制块（含 VS_FIXEDFILEINFO、StringFileInfo 与 VarFileInfo）。
func buildVersionInfo(ver string) []byte {
	return buildVersionInfoWithMeta(ver, activeProductMeta)
}

func buildVersionInfoWithMeta(ver string, meta productMeta) []byte {
	ver = strings.TrimSpace(strings.TrimPrefix(ver, "v"))
	if ver == "" {
		ver = defaultWinVersion
	}
	quad := parseVersionQuad(ver)
	fixed := buildFixedFileInfo(quad)
	strInfo := buildStringFileInfoWithMeta(ver, meta)
	varInfo := buildVarFileInfo()
	return encodeVersionNode("VS_VERSION_INFO", vsFixedFileInfoSize, 0, fixed, strInfo, varInfo)
}

// parseVersionQuad 把版本号字符串拆成 4 段 16 位整数（major.minor.patch.build）。
func parseVersionQuad(ver string) [4]uint16 {
	var out [4]uint16
	core := strings.SplitN(ver, "-", 2)[0]
	parts := strings.Split(core, ".")
	for i := 0; i < 4 && i < len(parts); i++ {
		if v, err := strconv.ParseUint(parts[i], 10, 16); err == nil {
			out[i] = uint16(v)
		}
	}
	return out
}

// buildFixedFileInfo 生成 52 字节的 VS_FIXEDFILEINFO。
func buildFixedFileInfo(q [4]uint16) []byte {
	buf := make([]byte, vsFixedFileInfoSize)
	le := binary.LittleEndian
	verMS := uint32(q[0])<<16 | uint32(q[1])
	verLS := uint32(q[2])<<16 | uint32(q[3])
	le.PutUint32(buf[0:], vsSignature)
	le.PutUint32(buf[4:], vsStrucVersion)
	le.PutUint32(buf[8:], verMS)
	le.PutUint32(buf[12:], verLS)
	le.PutUint32(buf[16:], verMS)
	le.PutUint32(buf[20:], verLS)
	le.PutUint32(buf[24:], vsFileFlagsMask)
	le.PutUint32(buf[32:], vsFileOSNTWin32)
	le.PutUint32(buf[36:], vsFileTypeApp)
	return buf
}

// buildStringFileInfo 构造 StringFileInfo → StringTable(000004B0) → 8 项标准版本属性。
func buildStringFileInfo(ver string) []byte {
	return buildStringFileInfoWithMeta(ver, defaultProductMeta())
}

func buildStringFileInfoWithMeta(ver string, meta productMeta) []byte {
	exeName := meta.BinaryName + ".exe"
	entries := [][2]string{
		{"CompanyName", meta.DisplayName},
		{"FileDescription", meta.DisplayName + " Desktop Gateway"},
		{"FileVersion", ver},
		{"InternalName", exeName},
		{"LegalCopyright", fmt.Sprintf("Copyright (c) %s %s", meta.CopyrightYear, meta.DisplayName)},
		{"OriginalFilename", exeName},
		{"ProductName", meta.DisplayName},
		{"ProductVersion", ver},
	}
	children := make([][]byte, 0, len(entries))
	for _, kv := range entries {
		val := encodeUTF16Z(kv[1])
		children = append(children, encodeVersionNode(kv[0], uint16(len(val)/2), 1, val))
	}
	table := encodeVersionNode("000004B0", 0, 1, nil, children...)
	return encodeVersionNode("StringFileInfo", 0, 1, nil, table)
}

// buildVarFileInfo 构造语言中性 + Unicode(0x04B0) 的 Translation 表。
func buildVarFileInfo() []byte {
	val := make([]byte, 4)
	binary.LittleEndian.PutUint16(val[0:], 0x0000) // Language-neutral
	binary.LittleEndian.PutUint16(val[2:], 0x04B0) // Unicode (1200)
	v := encodeVersionNode("Translation", uint16(len(val)), 0, val)
	return encodeVersionNode("VarFileInfo", 0, 1, nil, v)
}

// encodeVersionNode 按 Win32 版本资源通用头（wLength + wValueLength + wType + szKey + pad + Value + Children）编码节点。
func encodeVersionNode(key string, valLen, wType uint16, value []byte, children ...[]byte) []byte {
	keyBytes := encodeUTF16Z(key)
	buf := make([]byte, 6)
	le := binary.LittleEndian
	le.PutUint16(buf[2:], valLen)
	le.PutUint16(buf[4:], wType)
	buf = append(buf, keyBytes...)
	buf = pad4(buf)
	if len(value) > 0 {
		buf = append(buf, value...)
	}
	for _, child := range children {
		buf = pad4(buf)
		buf = append(buf, child...)
	}
	le.PutUint16(buf[0:], uint16(len(buf)))
	return buf
}

// pad4 将字节切片补齐 0 到 4 字节边界。
func pad4(b []byte) []byte {
	if rem := len(b) & 3; rem != 0 {
		return append(b, make([]byte, 4-rem)...)
	}
	return b
}

// encodeUTF16Z 将 Go 字符串编码为带末尾 NUL 的 UTF-16LE 字节序列。
func encodeUTF16Z(s string) []byte {
	u := utf16.Encode([]rune(s))
	buf := make([]byte, (len(u)+1)*2)
	for i, c := range u {
		binary.LittleEndian.PutUint16(buf[i*2:], c)
	}
	return buf
}
