//go:build ignore

// gen_syso.go generates rsrc_windows_amd64.syso directly from appicon.ico
// using only the Go standard library (no windres/rsrc/go-winres required).
package main

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"os"
)

const (
	rtIcon      = 3
	rtGroupIcon = 14
	langNeutral = 0x0000

	relAMD64Addr32NB = 0x0003
)

type icoDirHeader struct {
	Reserved uint16
	Type     uint16
	Count    uint16
}

type icoDirEntry struct {
	Width       uint8
	Height      uint8
	ColorCount  uint8
	Reserved    uint8
	Planes      uint16
	BitCount    uint16
	BytesInRes  uint32
	ImageOffset uint32
}

type resDirTable struct {
	Characteristics uint32
	TimeDateStamp   uint32
	MajorVersion    uint16
	MinorVersion    uint16
	NumNameEntries  uint16
	NumIDEntries    uint16
}

type resDirEntry struct {
	ID           uint32
	OffsetToData uint32
}

type resDataEntry struct {
	OffsetToData uint32
	Size         uint32
	CodePage     uint32
	Reserved     uint32
}

type coffHeader struct {
	Machine              uint16
	NumberOfSections     uint16
	TimeDateStamp        uint32
	PointerToSymbolTable uint32
	NumberOfSymbols      uint32
	SizeOfOptionalHeader uint16
	Characteristics      uint16
}

type coffSectionHeader struct {
	Name                 [8]byte
	VirtualSize          uint32
	VirtualAddress       uint32
	SizeOfRawData        uint32
	PointerToRawData     uint32
	PointerToRelocations uint32
	PointerToLinenumbers uint32
	NumberOfRelocations  uint16
	NumberOfLinenumbers  uint16
	Characteristics      uint32
}

type coffReloc struct {
	VirtualAddress   uint32
	SymbolTableIndex uint32
	Type             uint16
}

type coffSymbol struct {
	Name               [8]byte
	Value              uint32
	SectionNumber      int16
	Type               uint16
	StorageClass       uint8
	NumberOfAuxSymbols uint8
}

func align4(n uint32) uint32 {
	return (n + 3) &^ 3
}

func main() {
	inPath := "appicon.ico"
	outPath := "rsrc_windows_amd64.syso"
	if len(os.Args) >= 2 {
		inPath = os.Args[1]
	}
	if len(os.Args) >= 3 {
		outPath = os.Args[2]
	}

	raw, err := os.ReadFile(inPath)
	if err != nil {
		fmt.Fprintf(os.Stderr, "读取图标文件失败: %v\n", err)
		os.Exit(1)
	}
	if len(raw) < 6 {
		fmt.Fprintf(os.Stderr, "图标文件过短\n")
		os.Exit(1)
	}

	var hdr icoDirHeader
	if err := binary.Read(bytes.NewReader(raw[:6]), binary.LittleEndian, &hdr); err != nil {
		fmt.Fprintf(os.Stderr, "解析 ICO 头失败: %v\n", err)
		os.Exit(1)
	}
	if hdr.Type != 1 || hdr.Count == 0 {
		fmt.Fprintf(os.Stderr, "不是有效的 ICO 图标文件 (type=%d, count=%d)\n", hdr.Type, hdr.Count)
		os.Exit(1)
	}

	n := int(hdr.Count)
	entries := make([]icoDirEntry, n)
	images := make([][]byte, n)
	for i := 0; i < n; i++ {
		off := 6 + i*16
		if off+16 > len(raw) {
			fmt.Fprintf(os.Stderr, "ICO 目录项越界\n")
			os.Exit(1)
		}
		_ = binary.Read(bytes.NewReader(raw[off:off+16]), binary.LittleEndian, &entries[i])
		end := uint64(entries[i].ImageOffset) + uint64(entries[i].BytesInRes)
		if end > uint64(len(raw)) {
			fmt.Fprintf(os.Stderr, "ICO 图像数据越界\n")
			os.Exit(1)
		}
		images[i] = raw[entries[i].ImageOffset:end]
	}

	// Build GRPICONDIR resource payload.
	var grpBuf bytes.Buffer
	_ = binary.Write(&grpBuf, binary.LittleEndian, icoDirHeader{Reserved: 0, Type: 1, Count: hdr.Count})
	for i, e := range entries {
		grpBuf.Write([]byte{e.Width, e.Height, e.ColorCount, e.Reserved})
		_ = binary.Write(&grpBuf, binary.LittleEndian, e.Planes)
		_ = binary.Write(&grpBuf, binary.LittleEndian, e.BitCount)
		_ = binary.Write(&grpBuf, binary.LittleEndian, e.BytesInRes)
		_ = binary.Write(&grpBuf, binary.LittleEndian, uint16(i+1))
	}
	grpData := grpBuf.Bytes()

	// Layout .rsrc section:
	// [root dir: 16 + 2*8 = 32]
	// [RT_ICON name dir: 16 + n*8]
	// [RT_GROUP_ICON name dir: 16 + 1*8 = 24]
	// [n lang dirs for RT_ICON: n * 24]
	// [1 lang dir for RT_GROUP_ICON: 24]
	// [(n + 1) IMAGE_RESOURCE_DATA_ENTRY structs: (n+1) * 16]
	// [n icon image blobs (4-byte aligned)]
	// [grpData blob (4-byte aligned)]
	rootDirOff := uint32(0)
	rtIconDirOff := uint32(16 + 2*8)
	rtGroupDirOff := rtIconDirOff + uint32(16+n*8)
	iconLangBase := rtGroupDirOff + uint32(16+8)
	grpLangOff := iconLangBase + uint32(n*24)
	dataEntryBase := grpLangOff + 24
	blobOffset := dataEntryBase + uint32((n+1)*16)

	var rsrc bytes.Buffer
	var relocs []coffReloc

	// Root directory (2 ID entries: RT_ICON=3, RT_GROUP_ICON=14)
	_ = binary.Write(&rsrc, binary.LittleEndian, resDirTable{NumIDEntries: 2})
	_ = binary.Write(&rsrc, binary.LittleEndian, resDirEntry{ID: rtIcon, OffsetToData: 0x80000000 | rtIconDirOff})
	_ = binary.Write(&rsrc, binary.LittleEndian, resDirEntry{ID: rtGroupIcon, OffsetToData: 0x80000000 | rtGroupDirOff})
	_ = rootDirOff

	// RT_ICON name/id directory
	_ = binary.Write(&rsrc, binary.LittleEndian, resDirTable{NumIDEntries: uint16(n)})
	for i := 0; i < n; i++ {
		_ = binary.Write(&rsrc, binary.LittleEndian, resDirEntry{
			ID:           uint32(i + 1),
			OffsetToData: 0x80000000 | (iconLangBase + uint32(i*24)),
		})
	}

	// RT_GROUP_ICON name/id directory (ID 1)
	_ = binary.Write(&rsrc, binary.LittleEndian, resDirTable{NumIDEntries: 1})
	_ = binary.Write(&rsrc, binary.LittleEndian, resDirEntry{
		ID:           1,
		OffsetToData: 0x80000000 | grpLangOff,
	})

	// Language directories for RT_ICON
	for i := 0; i < n; i++ {
		_ = binary.Write(&rsrc, binary.LittleEndian, resDirTable{NumIDEntries: 1})
		_ = binary.Write(&rsrc, binary.LittleEndian, resDirEntry{
			ID:           langNeutral,
			OffsetToData: dataEntryBase + uint32(i*16),
		})
	}

	// Language directory for RT_GROUP_ICON
	_ = binary.Write(&rsrc, binary.LittleEndian, resDirTable{NumIDEntries: 1})
	_ = binary.Write(&rsrc, binary.LittleEndian, resDirEntry{
		ID:           langNeutral,
		OffsetToData: dataEntryBase + uint32(n*16),
	})

	// IMAGE_RESOURCE_DATA_ENTRY entries + record relocations
	curBlob := blobOffset
	imgOffsets := make([]uint32, n)
	for i := 0; i < n; i++ {
		imgOffsets[i] = curBlob
		relocs = append(relocs, coffReloc{
			VirtualAddress:   uint32(rsrc.Len()),
			SymbolTableIndex: 0,
			Type:             relAMD64Addr32NB,
		})
		_ = binary.Write(&rsrc, binary.LittleEndian, resDataEntry{
			OffsetToData: curBlob,
			Size:         uint32(len(images[i])),
		})
		curBlob = align4(curBlob + uint32(len(images[i])))
	}
	grpOffset := curBlob
	relocs = append(relocs, coffReloc{
		VirtualAddress:   uint32(rsrc.Len()),
		SymbolTableIndex: 0,
		Type:             relAMD64Addr32NB,
	})
	_ = binary.Write(&rsrc, binary.LittleEndian, resDataEntry{
		OffsetToData: grpOffset,
		Size:         uint32(len(grpData)),
	})

	// Image payloads
	for i, img := range images {
		rsrc.Write(img)
		for uint32(rsrc.Len()) < align4(uint32(rsrc.Len())) {
			rsrc.WriteByte(0)
		}
		_ = imgOffsets[i]
	}
	rsrc.Write(grpData)
	for uint32(rsrc.Len()) < align4(uint32(rsrc.Len())) {
		rsrc.WriteByte(0)
	}

	rsrcBytes := rsrc.Bytes()
	rawDataPtr := uint32(20 + 40)
	relocPtr := rawDataPtr + uint32(len(rsrcBytes))
	symPtr := relocPtr + uint32(len(relocs)*10)

	var out bytes.Buffer
	_ = binary.Write(&out, binary.LittleEndian, coffHeader{
		Machine:              0x8664, // IMAGE_FILE_MACHINE_AMD64
		NumberOfSections:     1,
		PointerToSymbolTable: symPtr,
		NumberOfSymbols:      1,
		Characteristics:      0x0004,
	})
	var sec coffSectionHeader
	copy(sec.Name[:], ".rsrc")
	sec.SizeOfRawData = uint32(len(rsrcBytes))
	sec.PointerToRawData = rawDataPtr
	sec.PointerToRelocations = relocPtr
	sec.NumberOfRelocations = uint16(len(relocs))
	sec.Characteristics = 0x40000040
	_ = binary.Write(&out, binary.LittleEndian, sec)

	out.Write(rsrcBytes)
	for _, r := range relocs {
		_ = binary.Write(&out, binary.LittleEndian, r.VirtualAddress)
		_ = binary.Write(&out, binary.LittleEndian, r.SymbolTableIndex)
		_ = binary.Write(&out, binary.LittleEndian, r.Type)
	}

	var sym coffSymbol
	copy(sym.Name[:], ".rsrc")
	sym.SectionNumber = 1
	sym.StorageClass = 3 // IMAGE_SYM_CLASS_STATIC
	_ = binary.Write(&out, binary.LittleEndian, sym)

	// Empty COFF string table (4-byte length field).
	_ = binary.Write(&out, binary.LittleEndian, uint32(4))

	if err := os.WriteFile(outPath, out.Bytes(), 0644); err != nil {
		fmt.Fprintf(os.Stderr, "写入 %s 失败: %v\n", outPath, err)
		os.Exit(1)
	}
	fmt.Printf("已生成 %s (%d 字节，包含 %d 个图标分辨率)\n", outPath, out.Len(), n)
}
