package pdftext

import (
	"bytes"
	"compress/zlib"
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"
)

// build makes a PDF of objects, numbered from 1, with a cross-reference table that is wrong on purpose: the
// reader finds objects by scanning.
func build(objs ...string) []byte {
	var b bytes.Buffer
	b.WriteString("%PDF-1.7\n%\xe2\xe3\xcf\xd3\n")
	for i, o := range objs {
		fmt.Fprintf(&b, "%d 0 obj\n%s\nendobj\n", i+1, o)
	}
	b.WriteString("xref\n0 1\n0000000000 65535 f \ntrailer\n<< /Root 1 0 R /Size 9 >>\nstartxref\n12\n%%EOF\n")
	return b.Bytes()
}

func flated(s string) string {
	var z bytes.Buffer
	w := zlib.NewWriter(&z)
	w.Write([]byte(s))
	w.Close()
	return fmt.Sprintf("<< /Length %d /Filter /FlateDecode >>\nstream\n%s\nendstream", z.Len(), z.String())
}

func plain(s string) string {
	return fmt.Sprintf("<< /Length %d >>\nstream\n%s\nendstream", len(s), s)
}

func TestTextOfAChromePDF(t *testing.T) {
	b, err := os.ReadFile("testdata/chrome.pdf")
	if err != nil {
		t.Fatal(err)
	}
	pages, err := Pages(b)
	if err != nil {
		t.Fatal(err)
	}
	if len(pages) != 2 {
		t.Fatalf("%d pages", len(pages))
	}
	if want := "Invoice 4711\nTotal: 123,45 EUR — Grüße"; pages[0].Text != want {
		t.Errorf("page 1: %q, want %q", pages[0].Text, want)
	}
	if pages[1].Text != "Second page text" {
		t.Errorf("page 2: %q", pages[1].Text)
	}
	if pages[0].Width < 590 || pages[0].Width > 615 || pages[0].Height < 790 || pages[0].Height > 845 {
		t.Errorf("page 1 is %vx%v pt", pages[0].Width, pages[0].Height)
	}
}

func TestLatinFontsFormsAndInheritance(t *testing.T) {
	content := "BT /F1 12 Tf 72 720 Td (Hello) Tj 40 0 Td [(W) 120 (orld) -400 (again)] TJ 0 -14 Td <4772FC 8065> Tj ET /X1 Do"
	pdf := build(
		"<< /Type /Catalog /Pages 2 0 R >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 /MediaBox [0 0 595 842] /Resources << /Font << /F1 5 0 R >> /XObject << /X1 6 0 R >> >> >>",
		"<< /Type /Page /Parent 2 0 R /Contents 4 0 R >>",
		flated(content),
		"<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica /Encoding << /BaseEncoding /WinAnsiEncoding /Differences [128 /germandbls] >> >>",
		strings.Replace(plain("BT /F1 10 Tf 72 100 Td (Footer \\(1\\)) Tj ET"), "<< ", "<< /Subtype /Form ", 1),
	)
	pages, err := Pages(pdf)
	if err != nil {
		t.Fatal(err)
	}
	if len(pages) != 1 || pages[0].Width != 595 {
		t.Fatalf("%+v", pages)
	}
	if want := "Hello World again\nGrüße\nFooter (1)"; pages[0].Text != want {
		t.Errorf("%q, want %q", pages[0].Text, want)
	}
}

func TestToUnicodeAndObjectStreams(t *testing.T) {
	cmap := "/CIDInit /ProcSet findresource begin 1 begincodespacerange <0000> <FFFF> endcodespacerange " +
		"2 beginbfchar <0001> <0048> <0002> <00E9> endbfchar 1 beginbfrange <0010> <0012> <0061> endbfrange end"
	pad := func(s string, n int) string { return s + strings.Repeat(" ", n-len(s)) }
	objstm := pad("5 0 6 100", 60) +
		pad("<< /Type /Font /Subtype /Type0 /Encoding /Identity-H /ToUnicode 7 0 R /DescendantFonts [6 0 R] >>", 100) +
		"<< /Type /Font /Subtype /CIDFontType2 /DW 600 >>"
	pdf := build(
		"<< /Type /Catalog /Pages 2 0 R >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /Contents 4 0 R /Resources << /Font << /F1 5 0 R >> >> /MediaBox [0 0 612 792] >>",
		flated("BT /F1 11 Tf 10 10 Td <000100020010001100120012> Tj ET"),
		"null",
		"null",
		flated(cmap),
		strings.Replace(flated(objstm), "<< ", "<< /Type /ObjStm /N 2 /First 60 ", 1),
	)
	// The plain objects 5 and 6 are null here: the object stream's own come in for them only where none is.
	pdf = bytes.Replace(pdf, []byte("5 0 obj\nnull"), []byte("5 0 xbj\nnull"), 1)
	pdf = bytes.Replace(pdf, []byte("6 0 obj\nnull"), []byte("6 0 xbj\nnull"), 1)
	pages, err := Pages(pdf)
	if err != nil {
		t.Fatal(err)
	}
	if len(pages) != 1 || pages[0].Text != "Héabcc" || pages[0].Unread {
		t.Errorf("%+v", pages)
	}
}

func TestWhatIsNotReadIsSaid(t *testing.T) {
	if _, err := Pages([]byte("hello")); !errors.Is(err, ErrNotPDF) {
		t.Errorf("not a PDF: %v", err)
	}
	enc := append(build("<< /Type /Catalog /Pages 2 0 R >>", "<< /Type /Pages /Kids [] >>"), []byte("trailer\n<< /Root 1 0 R /Encrypt 3 0 R >>\n")...)
	if _, err := Pages(enc); !errors.Is(err, ErrEncrypted) {
		t.Errorf("encrypted: %v", err)
	}
	if _, err := Pages(make([]byte, MaxBytes+1)); !errors.Is(err, ErrTooLarge) {
		t.Errorf("too large: %v", err)
	}
	// Broken files end in an error or in pages, never in a crash.
	b, _ := os.ReadFile("testdata/chrome.pdf")
	for _, cut := range []int{20, 500, 5000, len(b) / 2, len(b) - 30} {
		_, _ = Pages(b[:cut])
	}
	deep := build("<< /Type /Catalog /Pages 2 0 R >>", "<< /Type /Pages /Kids [3 0 R] >>",
		"<< /Type /Page /Contents 4 0 R >>", plain("BT "+strings.Repeat("[", 10000)+" ET"))
	if _, err := Pages(deep); err != nil {
		t.Errorf("deep arrays: %v", err)
	}
}

func FuzzPages(f *testing.F) {
	b, _ := os.ReadFile("testdata/chrome.pdf")
	f.Add(b)
	f.Fuzz(func(t *testing.T, data []byte) { _, _ = Pages(data) })
}
