//! Files the site makes in code, so that none lies in the repository.

use std::sync::LazyLock;

pub const HEAVY_IMAGE_SIDE: usize = 1600;

/// How long the clip of `/captions` is.
pub const TALK_SECONDS: usize = 6;

pub const PDF_PAGES: [&str; 2] = ["Quarterly report", "Second page: totals"];

pub(crate) const CAPTIONS_EN: &str = "WEBVTT\n\n00:00.000 --> 00:02.000\nWelcome to the talk.\n\n\
    00:02.000 --> 00:04.000\nBuilds are slow because of links.\n\n00:04.000 --> 00:06.000\nThank you for listening.\n";

pub(crate) const CAPTIONS_DE: &str = "WEBVTT\n\n00:00.000 --> 00:02.000\nWillkommen zum Vortrag.\n\n\
    00:02.000 --> 00:04.000\nBuilds sind langsam wegen des Linkens.\n\n00:04.000 --> 00:06.000\nDanke fürs Zuhören.\n";

pub(crate) const PIXEL: &[u8] = b"GIF89a\x01\x00\x01\x00\x80\x00\x00\x00\x00\x00\xff\xff\xff!\xf9\x04\x01\x00\x00\x00\x00,\x00\x00\x00\x00\x01\x00\x01\x00\x00\x02\x02D\x01\x00;";

/// A picture that does not compress: about 10 MB, 1600 by 1600.
pub(crate) fn noise() -> &'static [u8] {
    static NOISE: LazyLock<Vec<u8>> = LazyLock::new(|| {
        let mut state = 55u32;
        png(HEAVY_IMAGE_SIDE, HEAVY_IMAGE_SIDE, || {
            state ^= state << 13;
            state ^= state >> 17;
            state ^= state << 5;
            let [r, g, b, _] = state.to_le_bytes();
            [r, g, b, 255]
        })
    });
    &NOISE
}

pub(crate) fn dot() -> Vec<u8> {
    png(1, 1, || [204, 0, 0, 255])
}

/// A PNG whose pixels are stored as they are, which needs no compressor.
fn png(width: usize, height: usize, mut pixel: impl FnMut() -> [u8; 4]) -> Vec<u8> {
    let mut rows = Vec::with_capacity(height * (1 + width * 4));
    for _ in 0..height {
        rows.extend([0]); // no filter
        for _ in 0..width {
            rows.extend(pixel());
        }
    }
    let mut data = vec![0x78, 0x01];
    let mut blocks = rows.chunks(65535).peekable();
    while let Some(block) = blocks.next() {
        data.push(blocks.peek().is_none() as u8);
        data.extend((block.len() as u16).to_le_bytes());
        data.extend((!(block.len() as u16)).to_le_bytes());
        data.extend(block);
    }
    data.extend(adler32(&rows).to_be_bytes());

    let mut head = Vec::new();
    head.extend((width as u32).to_be_bytes());
    head.extend((height as u32).to_be_bytes());
    head.extend([8, 6, 0, 0, 0]); // 8 bits, RGBA
    let mut out = b"\x89PNG\r\n\x1a\n".to_vec();
    for (name, body) in [(b"IHDR", &head), (b"IDAT", &data), (b"IEND", &Vec::new())] {
        out.extend((body.len() as u32).to_be_bytes());
        let from = out.len();
        out.extend(name);
        out.extend(body);
        let sum = crc32(&out[from..]);
        out.extend(sum.to_be_bytes());
    }
    out
}

fn adler32(data: &[u8]) -> u32 {
    let (mut a, mut b) = (1u32, 0u32);
    for chunk in data.chunks(5552) {
        for byte in chunk {
            a += u32::from(*byte);
            b += a;
        }
        a %= 65521;
        b %= 65521;
    }
    b << 16 | a
}

fn crc32(data: &[u8]) -> u32 {
    static TABLE: LazyLock<[u32; 256]> = LazyLock::new(|| {
        std::array::from_fn(|i| {
            (0..8).fold(i as u32, |c, _| {
                if c & 1 == 1 {
                    0xedb8_8320 ^ (c >> 1)
                } else {
                    c >> 1
                }
            })
        })
    });
    !data.iter().fold(!0u32, |c, byte| {
        TABLE[((c ^ u32::from(*byte)) & 0xff) as usize] ^ (c >> 8)
    })
}

/// 16-bit mono at 8 kHz; `tone` in hertz, 0 is silence.
pub(crate) fn wav(seconds: usize, tone: f32) -> Vec<u8> {
    const RATE: usize = 8000;
    let samples = seconds * RATE;
    let mut out = b"RIFF".to_vec();
    out.extend((36 + samples as u32 * 2).to_le_bytes());
    out.extend(b"WAVEfmt ");
    out.extend(16u32.to_le_bytes());
    out.extend(1u16.to_le_bytes()); // PCM
    out.extend(1u16.to_le_bytes()); // one channel
    out.extend((RATE as u32).to_le_bytes());
    out.extend((RATE as u32 * 2).to_le_bytes());
    out.extend(2u16.to_le_bytes());
    out.extend(16u16.to_le_bytes());
    out.extend(b"data");
    out.extend((samples as u32 * 2).to_le_bytes());
    for i in 0..samples {
        let turn = i as f32 * tone / RATE as f32 * std::f32::consts::TAU;
        out.extend(((turn.sin() * 3000.0) as i16).to_le_bytes());
    }
    out
}

/// Two pages of text, one line of [`PDF_PAGES`] each.
pub(crate) fn pdf() -> Vec<u8> {
    let mut objects = vec![
        "<< /Type /Catalog /Pages 2 0 R >>".to_string(),
        "<< /Type /Pages /Kids [4 0 R 6 0 R] /Count 2 >>".to_string(),
        "<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica >>".to_string(),
    ];
    for (i, text) in PDF_PAGES.iter().enumerate() {
        let draw = format!("BT /F1 24 Tf 72 720 Td ({text}) Tj ET");
        objects.push(format!(
            "<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] /Contents {} 0 R /Resources << /Font << /F1 3 0 R >> >> >>",
            5 + 2 * i
        ));
        objects.push(format!(
            "<< /Length {} >>\nstream\n{draw}\nendstream",
            draw.len()
        ));
    }
    let mut out = "%PDF-1.4\n".to_string();
    let mut table = "0000000000 65535 f \n".to_string();
    for (i, object) in objects.iter().enumerate() {
        table.push_str(&format!("{:010} 00000 n \n", out.len()));
        out.push_str(&format!("{} 0 obj\n{object}\nendobj\n", i + 1));
    }
    let start = out.len();
    let size = objects.len() + 1;
    out.push_str(&format!(
        "xref\n0 {size}\n{table}trailer\n<< /Size {size} /Root 1 0 R >>\nstartxref\n{start}\n%%EOF\n"
    ));
    out.into_bytes()
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn checksums_are_the_known_ones() {
        assert_eq!(crc32(b"123456789"), 0xcbf4_3926);
        assert_eq!(adler32(b"Wikipedia"), 0x11e6_0398);
    }

    #[test]
    fn the_pdf_table_points_at_its_objects() {
        let pdf = String::from_utf8(pdf()).unwrap();
        let table = &pdf[pdf.rfind("\nxref\n").unwrap() + 1..];
        for (i, line) in table
            .lines()
            .skip(3)
            .take_while(|l| l.ends_with("n "))
            .enumerate()
        {
            let at: usize = line[..10].parse().unwrap();
            assert!(pdf[at..].starts_with(&format!("{} 0 obj", i + 1)));
        }
    }
}
