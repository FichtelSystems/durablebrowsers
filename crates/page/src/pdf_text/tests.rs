use super::*;
use crate::Kind;
use crate::tree::tests::Dice;

const CHROME: &[u8] = include_bytes!("../../testdata/pdf/chrome.pdf");

/// A PDF of objects, numbered from 1. Its cross-reference table is wrong on purpose.
fn build(objects: &[&str]) -> Vec<u8> {
    let mut out = "%PDF-1.7\n".to_string();
    for (i, object) in objects.iter().enumerate() {
        out += &format!("{} 0 obj\n{object}\nendobj\n", i + 1);
    }
    out += "xref\n0 1\n0000000000 65535 f \ntrailer\n<< /Root 1 0 R /Size 9 >>\nstartxref\n12\n%%EOF\n";
    out.into_bytes()
}

fn stream(entries: &str, data: &str) -> String {
    format!(
        "<< {entries} /Length {} >>\nstream\n{data}\nendstream",
        data.len()
    )
}

fn hexed(entries: &str, data: &str) -> String {
    let hex: String = data.bytes().map(|b| format!("{b:02x}")).collect();
    stream(&format!("{entries} /Filter /AHx"), &(hex + ">"))
}

const CATALOG: &str = "<< /Type /Catalog /Pages 2 0 R >>";

#[test]
fn the_text_of_a_pdf_that_chrome_printed() {
    let pages = read(CHROME).unwrap();
    assert_eq!(pages.len(), 2);
    assert_eq!(pages[0].text, "Invoice 4711\nTotal: 123,45 EUR — Grüße");
    assert_eq!(pages[1].text, "Second page text");
    assert!((590.0..615.0).contains(&pages[0].width));
    assert!((790.0..845.0).contains(&pages[0].height));
    assert!(!pages[0].unread);
}

#[test]
fn latin_fonts_forms_and_what_a_page_inherits() {
    let content = "BT /F1 12 Tf 72 720 Td (Hello) Tj 40 0 Td [(W) 120 (orld) -400 (again)] TJ 0 -14 Td \
                   <4772FC 8065> Tj ET BI /W 1 ID ( Tj) EI /X1 Do";
    let pdf = build(&[
        CATALOG,
        "<< /Type /Pages /Kids [3 0 R] /Count 1 /MediaBox [0 0 595 842] /Resources \
         << /Font << /F1 5 0 R >> /XObject << /X1 6 0 R >> >> >>",
        "<< /Type /Page /Parent 2 0 R /Contents 4 0 R /Rotate 90 >>",
        &hexed("", content),
        "<< /Type /Font /Subtype /Type1 /Encoding << /BaseEncoding /WinAnsiEncoding \
         /Differences [128 /germandbls] >> >>",
        &stream(
            "/Subtype /Form",
            "BT /F1 10 Tf 72 100 Td (Footer \\(1\\)) Tj ET",
        ),
    ]);
    let pages = read(&pdf).unwrap();
    assert_eq!(pages.len(), 1);
    assert_eq!(pages[0].text, "Hello World again\nGrüße\nFooter (1)");
    assert_eq!((pages[0].width, pages[0].height), (842.0, 595.0));
}

#[test]
fn fonts_with_a_map_and_objects_in_a_stream() {
    let map = "1 begincodespacerange <0000> <FFFF> endcodespacerange 2 beginbfchar <0001> <0048> \
               <0002> <00E9> endbfchar 1 beginbfrange <0010> <0012> <0061> endbfrange end";
    let font = "<< /Subtype /Type0 /ToUnicode 6 0 R /DescendantFonts [21 0 R] >>";
    let inner = "<< /DW 600 >>";
    let index = format!("20 0 21 {} ", font.len() + 1);
    let packed = format!("{index}{font} {inner}");
    let entries = format!("/Type /ObjStm /N 2 /First {}", index.len());
    let pdf = build(&[
        CATALOG,
        "<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
        "<< /Type /Page /Contents 4 0 R /Resources << /Font << /F1 20 0 R >> >> >>",
        &stream("", "BT /F1 11 Tf 10 10 Td <000100020010001100120012> Tj ET"),
        &hexed(&entries, &packed),
        &stream("", map),
    ]);
    let pages = read(&pdf).unwrap();
    assert_eq!((pages[0].text.as_str(), pages[0].unread), ("Héabcc", false));
    // A code without a text is said.
    let content = String::from_utf8(pdf)
        .unwrap()
        .replace("<00010002", "<0f010002");
    let pages = read(content.as_bytes()).unwrap();
    assert_eq!((pages[0].text.as_str(), pages[0].unread), ("éabcc", true));
}

#[test]
fn what_is_not_read_is_said() {
    let e = read(b"hello").unwrap_err();
    assert_eq!((e.kind, e.text.as_str()), (Kind::Argument, "not a PDF"));
    let mut encrypted = build(&[CATALOG, "<< /Type /Pages /Kids [] >>"]);
    encrypted.extend(b"trailer\n<< /Root 1 0 R /Encrypt 3 0 R >>\n");
    assert_eq!(read(&encrypted).unwrap_err().kind, Kind::Refused);
    let e = read(&vec![0; MAX_BYTES + 1]).unwrap_err();
    assert!(e.text.contains("64 MB"), "{e}");
}

#[test]
fn a_file_that_wants_too_much_ends_in_time() {
    let pages = "<< /Type /Pages /Kids [3 0 R] >>";
    let page = "<< /Contents 4 0 R /Resources << /XObject << /X 4 0 R >> >> >>";
    let nested = stream("", &format!("BT {} ET", "[".repeat(100_000)));
    // A form that draws itself, many times.
    let itself = stream("/Subtype /Form", &"/X Do ".repeat(5000));
    let begun = "9 0 obj (".repeat(100_000);
    let arrays = "9 0 obj [".repeat(100_000);
    let mut files = vec![
        build(&[CATALOG, pages, page, &nested]),
        build(&[CATALOG, pages, page, &itself]),
        build(&[CATALOG, "<< /Kids [2 0 R << /Kids [2 0 R] >>] >>"]),
        build(&[CATALOG, "2 0 R"]),
        build(&[&begun]),
        build(&[&arrays]),
    ];
    files.push([&b"%PDF-1.7 "[..], &b"1 ".repeat(4 << 20), b" obj"].concat());
    for (i, file) in files.iter().enumerate() {
        let began = Instant::now();
        let _ = read(file);
        let took = began.elapsed();
        assert!(
            took < LIMIT + Duration::from_secs(5),
            "file {i} took {took:?}"
        );
    }
    // What follows an object without an end is still read.
    let broken = build(&[
        CATALOG,
        pages,
        "<< /Contents 5 0 R >>",
        "(no end",
        &stream("", "(Here) Tj"),
    ]);
    assert_eq!(read(&broken).unwrap()[0].text, "Here");
}

#[test]
fn a_damaged_file_ends_in_pages_or_an_error() {
    let plain = build(&[
        CATALOG,
        "<< /Kids [3 0 R 3 0 R] /MediaBox [0 0 9 9] >>",
        "<< /Contents [4 0 R 5 0 R] /Resources << /Font << /F 6 0 R >> /XObject << /X 5 0 R >> >> >>",
        &hexed(
            "/DecodeParms << /Predictor 12 /Columns 3 >>",
            "BT /F 1 Tf (a) Tj [(b) -300 (c)] TJ ET /X Do",
        ),
        &stream(
            "/Subtype /Form /Filter [/A85 /Fl]",
            "BT (form) ' 1 2 (x) \" T* ET",
        ),
        "<< /Subtype /Type0 /ToUnicode 7 0 R /DescendantFonts [<< /W [1 [2 3] 4 5 6] >>] >>",
        &stream(
            "",
            "1 beginbfrange <00> <ff> <0041> <01> <02> [<0041> <0042>] endbfrange",
        ),
    ]);
    let mut dice = Dice(11);
    let mut read_well = 0;
    for file in [CHROME, &plain] {
        for round in 0..500 {
            let mut damaged = file.to_vec();
            if round % 5 == 0 {
                damaged.truncate(dice.roll(file.len()));
            }
            for _ in 0..=dice.roll(12) {
                if damaged.is_empty() {
                    break;
                }
                let at = dice.roll(damaged.len());
                match dice.roll(3) {
                    0 => damaged[at] = dice.roll(256) as u8,
                    1 => damaged[at] = dice.one_of(b"0123456789<>[]()/ R-.%"),
                    _ => {
                        let end = damaged.len().min(at + dice.roll(40));
                        damaged.drain(at..end);
                    }
                }
            }
            read_well += usize::from(read(&damaged).is_ok());
        }
    }
    assert!(read_well > 300, "{read_well}");
}

#[test]
fn deflate_takes_any_bytes() {
    let mut dice = Dice(5);
    for _ in 0..20_000 {
        let mut input: Vec<u8> = (0..dice.roll(200)).map(|_| dice.roll(256) as u8).collect();
        if let Some(first) = input.first_mut() {
            // A block with codes of its own, the case with the most ways to be wrong.
            *first = *first & !7 | 5;
        }
        if let Some(out) = inflate::inflate(&input, 10_000) {
            assert!(out.len() <= 10_000);
        }
    }
}
