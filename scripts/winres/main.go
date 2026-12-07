// Command winres writes the Windows resources of the three exes.
package main

import (
	"bytes"
	"encoding/binary"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"unicode/utf16"
)

const IconID = 1

const (
	rtIcon      = 3
	rtGroupIcon = 14
	rtVersion   = 16
	rtManifest  = 24
)

const langEnUS = 0x0409

type exe struct {
	dir         string // the command's folder
	file        string // its exe's name
	description string // FileDescription: what Task Manager and the Start menu show
}

var exes = []exe{
	{"cmd/durablebrowsers", "durablebrowsers.exe", "durablebrowsers"},
	{"cmd/durablebrowsersw", "durablebrowsersw.exe", "durablebrowsers"},
	{"cmd/durablebrowsers-setup", "durablebrowsers-setup.exe", "durablebrowsers setup"},
}

const SysoName = "rsrc_windows_amd64.syso"

const DevVersion = "0.1.0"

func main() {
	version := flag.String("version", DevVersion, "the version the exes carry (X.Y.Z)")
	icon := flag.String("icon", "packaging/durablebrowsers.ico", "the icon")
	flag.Parse()
	ico, err := os.ReadFile(*icon)
	if err != nil {
		fail(err)
	}
	for _, e := range exes {
		obj, err := build(e, *version, ico)
		if err != nil {
			fail(err)
		}
		out := filepath.Join(filepath.FromSlash(e.dir), SysoName)
		if err := os.WriteFile(out, obj, 0o644); err != nil {
			fail(err)
		}
		fmt.Printf("wrote %s (%s %s)\n", out, e.file, *version)
	}
}

func fail(err error) {
	fmt.Fprintln(os.Stderr, "winres:", err)
	os.Exit(1)
}

type resource struct {
	typ, id uint32
	data    []byte
}

func build(e exe, version string, ico []byte) ([]byte, error) {
	nums, err := versionNumbers(version)
	if err != nil {
		return nil, err
	}
	icons, group, err := iconResources(ico)
	if err != nil {
		return nil, err
	}
	res := icons
	res = append(res,
		resource{rtGroupIcon, IconID, group},
		resource{rtVersion, 1, versionInfo(e, version, nums)},
		resource{rtManifest, 1, []byte(manifest(nums))},
	)
	return coff(res), nil
}

func versionNumbers(v string) ([4]uint16, error) {
	var out [4]uint16
	core, _, _ := strings.Cut(v, "-")
	core, _, _ = strings.Cut(core, "+")
	parts := strings.Split(core, ".")
	if len(parts) != 3 {
		return out, fmt.Errorf("version %q: X.Y.Z", v)
	}
	for n, p := range parts {
		x, err := strconv.ParseUint(p, 10, 16)
		if err != nil {
			return out, fmt.Errorf("version %q: %w", v, err)
		}
		out[n] = uint16(x)
	}
	return out, nil
}

func iconResources(ico []byte) ([]resource, []byte, error) {
	if len(ico) < 6 || binary.LittleEndian.Uint16(ico[2:]) != 1 {
		return nil, nil, fmt.Errorf("not an icon")
	}
	n := int(binary.LittleEndian.Uint16(ico[4:]))
	if len(ico) < 6+16*n {
		return nil, nil, fmt.Errorf("the icon is cut short")
	}
	var res []resource
	var group bytes.Buffer
	group.Write(ico[:6])
	for i := range n {
		e := ico[6+16*i : 6+16*i+16]
		size, off := binary.LittleEndian.Uint32(e[8:]), binary.LittleEndian.Uint32(e[12:])
		if uint64(off)+uint64(size) > uint64(len(ico)) {
			return nil, nil, fmt.Errorf("image %d is outside the icon", i)
		}
		id := uint32(i + 1)
		res = append(res, resource{rtIcon, id, ico[off : off+size]})
		group.Write(e[:12]) // width .. bytes in the image
		_ = binary.Write(&group, binary.LittleEndian, uint16(id))
	}
	return res, group.Bytes(), nil
}

func manifest(v [4]uint16) string {
	return `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>
<assembly xmlns="urn:schemas-microsoft-com:asm.v1" manifestVersion="1.0">
  <assemblyIdentity type="win32" name="FichtelSystems.durablebrowsers" version="` +
		fmt.Sprintf("%d.%d.%d.%d", v[0], v[1], v[2], v[3]) + `" processorArchitecture="amd64"/>
  <dependency>
    <dependentAssembly>
      <assemblyIdentity type="win32" name="Microsoft.Windows.Common-Controls" version="6.0.0.0" processorArchitecture="*" publicKeyToken="6595b64144ccf1df" language="*"/>
    </dependentAssembly>
  </dependency>
  <trustInfo xmlns="urn:schemas-microsoft-com:asm.v3">
    <security>
      <requestedPrivileges>
        <requestedExecutionLevel level="asInvoker" uiAccess="false"/>
      </requestedPrivileges>
    </security>
  </trustInfo>
  <compatibility xmlns="urn:schemas-microsoft-com:compatibility.v1">
    <application>
      <supportedOS Id="{8e0f7a12-bfb3-4fe8-b9a5-48fd50a15a9a}"/>
    </application>
  </compatibility>
  <application xmlns="urn:schemas-microsoft-com:asm.v3">
    <windowsSettings>
      <dpiAware xmlns="http://schemas.microsoft.com/SMI/2005/WindowsSettings">true/pm</dpiAware>
      <dpiAwareness xmlns="http://schemas.microsoft.com/SMI/2016/WindowsSettings">PerMonitorV2, PerMonitor</dpiAwareness>
    </windowsSettings>
  </application>
</assembly>
`
}

func versionInfo(e exe, version string, v [4]uint16) []byte {
	ms := uint32(v[0])<<16 | uint32(v[1])
	ls := uint32(v[2])<<16 | uint32(v[3])
	var fixed bytes.Buffer
	for _, x := range []uint32{
		0xFEEF04BD, 0x00010000, // signature, structure version
		ms, ls, ms, ls, // file and product version
		0x3F, 0, // flags mask, flags
		0x00040004, // VOS_NT_WINDOWS32
		0x1, 0,     // VFT_APP, no subtype
		0, 0, // date
	} {
		_ = binary.Write(&fixed, binary.LittleEndian, x)
	}
	strs := [][2]string{
		{"CompanyName", "Fichtel Systems"},
		{"FileDescription", e.description},
		{"FileVersion", version},
		{"InternalName", strings.TrimSuffix(e.file, ".exe")},
		{"LegalCopyright", "Fichtel Systems"},
		{"OriginalFilename", e.file},
		{"ProductName", "durablebrowsers"},
		{"ProductVersion", version},
	}
	var table []vnode
	for _, s := range strs {
		table = append(table, vnode{key: s[0], text: s[1], isText: true})
	}
	translation := []byte{0x09, 0x04, 0xB0, 0x04} // en-US, Unicode (1200)
	root := vnode{key: "VS_VERSION_INFO", value: fixed.Bytes(), kids: []vnode{
		{key: "StringFileInfo", isText: true, kids: []vnode{{key: "040904B0", isText: true, kids: table}}},
		{key: "VarFileInfo", isText: true, kids: []vnode{{key: "Translation", value: translation}}},
	}}
	return root.bytes()
}

type vnode struct {
	key    string
	value  []byte
	text   string
	isText bool
	kids   []vnode
}

func utf16z(s string) []byte {
	var b bytes.Buffer
	for _, u := range utf16.Encode([]rune(s)) {
		_ = binary.Write(&b, binary.LittleEndian, u)
	}
	b.Write([]byte{0, 0})
	return b.Bytes()
}

func pad4(b *bytes.Buffer) {
	for b.Len()%4 != 0 {
		b.WriteByte(0)
	}
}

func (n vnode) bytes() []byte {
	var b bytes.Buffer
	b.Write(make([]byte, 6)) // the three words, written last
	b.Write(utf16z(n.key))
	pad4(&b)
	value := n.value
	valueLen := len(value)
	typ := uint16(0)
	if n.isText {
		typ = 1
		if n.text != "" {
			value = utf16z(n.text)
			valueLen = len(value) / 2 // in characters, with the terminating zero
		}
	}
	b.Write(value)
	for _, k := range n.kids {
		pad4(&b)
		b.Write(k.bytes())
	}
	out := b.Bytes()
	binary.LittleEndian.PutUint16(out[0:], uint16(len(out)))
	binary.LittleEndian.PutUint16(out[2:], uint16(valueLen))
	binary.LittleEndian.PutUint16(out[4:], typ)
	return out
}

func coff(res []resource) []byte {
	sort.Slice(res, func(a, b int) bool {
		if res[a].typ != res[b].typ {
			return res[a].typ < res[b].typ
		}
		return res[a].id < res[b].id
	})
	var types []uint32
	byType := map[uint32][]int{}
	for n, r := range res {
		if len(byType[r.typ]) == 0 {
			types = append(types, r.typ)
		}
		byType[r.typ] = append(byType[r.typ], n)
	}
	dirSize := func(entries int) int { return 16 + 8*entries }

	off := dirSize(len(types))
	typeDir := map[uint32]int{}
	for _, t := range types {
		typeDir[t] = off
		off += dirSize(len(byType[t]))
	}
	langDir := make([]int, len(res))
	for n := range res {
		langDir[n] = off
		off += dirSize(1)
	}
	dataEntry := make([]int, len(res))
	for n := range res {
		dataEntry[n] = off
		off += 16
	}
	dataAt := make([]int, len(res))
	for n, r := range res {
		off = (off + 7) &^ 7
		dataAt[n] = off
		off += len(r.data)
	}
	section := make([]byte, (off+7)&^7)
	le := binary.LittleEndian
	dir := func(at, entries int) int {
		le.PutUint16(section[at+14:], uint16(entries)) // id entries; no named ones
		return at + 16
	}
	const subdir = 0x80000000
	e := dir(0, len(types))
	for _, t := range types {
		le.PutUint32(section[e:], t)
		le.PutUint32(section[e+4:], uint32(typeDir[t])|subdir)
		e += 8
		ie := dir(typeDir[t], len(byType[t]))
		for _, n := range byType[t] {
			le.PutUint32(section[ie:], res[n].id)
			le.PutUint32(section[ie+4:], uint32(langDir[n])|subdir)
			ie += 8
			le2 := dir(langDir[n], 1)
			le.PutUint32(section[le2:], langEnUS)
			le.PutUint32(section[le2+4:], uint32(dataEntry[n]))
		}
	}
	for n, r := range res {
		le.PutUint32(section[dataEntry[n]:], uint32(dataAt[n]))
		le.PutUint32(section[dataEntry[n]+4:], uint32(len(r.data)))
		copy(section[dataAt[n]:], r.data)
	}

	const (
		headerSize  = 20
		sectionSize = 40
		relocSize   = 10
	)
	rawAt := headerSize + sectionSize
	relocAt := rawAt + len(section)
	symAt := relocAt + relocSize*len(res)
	var b bytes.Buffer
	w := func(v any) { _ = binary.Write(&b, le, v) }
	w(uint16(0x8664)) // amd64
	w(uint16(1))      // one section
	w(uint32(0))      // no time stamp: the same input makes the same file
	w(uint32(symAt))
	w(uint32(1)) // one symbol
	w(uint16(0)) // no optional header
	w(uint16(0))
	b.WriteString(".rsrc\x00\x00\x00")
	w(uint32(0)) // virtual size
	w(uint32(0)) // virtual address
	w(uint32(len(section)))
	w(uint32(rawAt))
	w(uint32(relocAt))
	w(uint32(0)) // no line numbers
	w(uint16(len(res)))
	w(uint16(0))
	w(uint32(0x40000040)) // initialized data, readable
	b.Write(section)
	for n := range res {
		w(uint32(dataEntry[n])) // the field to fix
		w(uint32(0))            // the section's symbol
		w(uint16(3))            // IMAGE_REL_AMD64_ADDR32NB
	}
	b.WriteString(".rsrc\x00\x00\x00")
	w(uint32(0))   // value
	w(int16(1))    // section 1
	w(uint16(0))   // type
	b.WriteByte(3) // IMAGE_SYM_CLASS_STATIC
	b.WriteByte(0) // no aux symbols
	w(uint32(4))   // an empty string table: its own length
	return b.Bytes()
}
