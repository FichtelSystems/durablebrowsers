package main

import (
	"bytes"
	"debug/pe"
	"encoding/binary"
	"encoding/xml"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf16"
)

func readICO(t *testing.T) []byte {
	t.Helper()
	ico, err := os.ReadFile(filepath.Join("..", "..", "packaging", "durablebrowsers.ico"))
	if err != nil {
		t.Fatal(err)
	}
	return ico
}

// find walks the resource tree of a .rsrc section to the data of (type, id), the way Windows' loader does.
func find(t *testing.T, sec []byte, typ, id uint32) []byte {
	t.Helper()
	le := binary.LittleEndian
	lookup := func(dir int, key uint32) (uint32, bool) {
		named, ids := int(le.Uint16(sec[dir+12:])), int(le.Uint16(sec[dir+14:]))
		for n := range named + ids {
			e := dir + 16 + 8*n
			if le.Uint32(sec[e:]) == key {
				return le.Uint32(sec[e+4:]), true
			}
		}
		return 0, false
	}
	off, ok := lookup(0, typ)
	if !ok || off&0x80000000 == 0 {
		t.Fatalf("no directory of type %d", typ)
	}
	off, ok = lookup(int(off&^0x80000000), id)
	if !ok || off&0x80000000 == 0 {
		t.Fatalf("no directory of type %d id %d", typ, id)
	}
	off, ok = lookup(int(off&^0x80000000), langEnUS)
	if !ok || off&0x80000000 != 0 {
		t.Fatalf("no data of type %d id %d", typ, id)
	}
	at, size := le.Uint32(sec[off:]), le.Uint32(sec[off+4:])
	return sec[at : at+size]
}

func TestObjectHasTheResources(t *testing.T) {
	ico := readICO(t)
	obj, err := build(exes[2], "1.2.3", ico)
	if err != nil {
		t.Fatal(err)
	}
	f, err := pe.NewFile(bytes.NewReader(obj))
	if err != nil {
		t.Fatal(err)
	}
	if f.Machine != pe.IMAGE_FILE_MACHINE_AMD64 || len(f.Sections) != 1 || f.Sections[0].Name != ".rsrc" {
		t.Fatalf("machine %x, sections %d", f.Machine, len(f.Sections))
	}
	s := f.Sections[0]
	n := int(binary.LittleEndian.Uint16(ico[4:]))
	if len(s.Relocs) != n+3 {
		t.Fatalf("%d relocations, want %d", len(s.Relocs), n+3)
	}
	for _, r := range s.Relocs {
		if r.Type != 3 || r.SymbolTableIndex != 0 {
			t.Fatalf("relocation %+v", r)
		}
	}
	if len(f.COFFSymbols) != 1 || f.COFFSymbols[0].StorageClass != 3 || f.COFFSymbols[0].SectionNumber != 1 {
		t.Fatalf("symbols %+v", f.COFFSymbols)
	}
	sec, err := s.Data()
	if err != nil {
		t.Fatal(err)
	}

	group := find(t, sec, rtGroupIcon, IconID)
	if len(group) != 6+14*n || !bytes.Equal(group[:6], ico[:6]) {
		t.Fatalf("icon group of %d bytes", len(group))
	}
	for i := range n {
		e := ico[6+16*i:]
		size, off := binary.LittleEndian.Uint32(e[8:]), binary.LittleEndian.Uint32(e[12:])
		id := uint32(binary.LittleEndian.Uint16(group[6+14*i+12:]))
		if !bytes.Equal(find(t, sec, rtIcon, id), ico[off:off+size]) {
			t.Fatalf("icon image %d differs", i)
		}
	}

	man := find(t, sec, rtManifest, 1)
	var doc struct{ XMLName xml.Name }
	if err := xml.Unmarshal(man, &doc); err != nil || doc.XMLName.Local != "assembly" {
		t.Fatalf("manifest: %v", err)
	}
	for _, want := range []string{`version="1.2.3.0"`, "PerMonitorV2", "Microsoft.Windows.Common-Controls", `level="asInvoker"`} {
		if !strings.Contains(string(man), want) {
			t.Errorf("the manifest has no %s", want)
		}
	}

	ver := find(t, sec, rtVersion, 1)
	if int(binary.LittleEndian.Uint16(ver)) != len(ver) {
		t.Fatalf("version info of %d bytes says %d", len(ver), binary.LittleEndian.Uint16(ver))
	}
	text := utf16String(ver)
	for _, want := range []string{"VS_VERSION_INFO", "ProductName\x00durablebrowsers", "CompanyName\x00Fichtel Systems",
		"FileVersion\x001.2.3", "ProductVersion\x001.2.3", "OriginalFilename\x00durablebrowsers-setup.exe"} {
		if !strings.Contains(text, want) {
			t.Errorf("the version information has no %q", want)
		}
	}
	at := bytes.Index(ver, []byte{0xBD, 0x04, 0xEF, 0xFE})
	if at < 0 || binary.LittleEndian.Uint32(ver[at+8:]) != 1<<16|2 || binary.LittleEndian.Uint32(ver[at+12:]) != 3<<16 {
		t.Fatal("the fixed version information is not 1.2.3.0")
	}
}

func utf16String(b []byte) string {
	u := make([]uint16, len(b)/2)
	for n := range u {
		u[n] = binary.LittleEndian.Uint16(b[2*n:])
	}
	s := string(utf16.Decode(u))
	for strings.Contains(s, "\x00\x00") {
		s = strings.ReplaceAll(s, "\x00\x00", "\x00")
	}
	return s
}

func TestVersionNumbers(t *testing.T) {
	if v, err := versionNumbers("1.20.300"); err != nil || v != [4]uint16{1, 20, 300, 0} {
		t.Fatalf("%v %v", v, err)
	}
	for _, bad := range []string{"", "1.2", "1.2.x", "1.2.3.4", "70000.0.0"} {
		if _, err := versionNumbers(bad); err == nil {
			t.Errorf("accepted %q", bad)
		}
	}
}

func TestCommittedObjectsAreCurrent(t *testing.T) {
	ico := readICO(t)
	for _, e := range exes {
		obj, err := build(e, DevVersion, ico)
		if err != nil {
			t.Fatal(err)
		}
		have, err := os.ReadFile(filepath.Join("..", "..", filepath.FromSlash(e.dir), SysoName))
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(have, obj) {
			t.Errorf("%s/%s is not current: run `go run ./scripts/winres`", e.dir, SysoName)
		}
	}
}
