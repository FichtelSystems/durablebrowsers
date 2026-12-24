//! What a stream's bytes are packed with.

use super::inflate::inflate;
use super::lexer::from_hex;

/// How a Flate stream's rows were changed before they were packed.
pub(super) struct Predictor {
    pub(super) kind: usize,
    pub(super) columns: usize,
    pub(super) colors: usize,
    pub(super) bits: usize,
}

/// Undoes one filter; `None` for one that is not read (LZW, pictures) and for more than `max` bytes.
pub(super) fn unpack(
    filter: &str,
    predictor: &Predictor,
    input: &[u8],
    max: usize,
) -> Option<Vec<u8>> {
    match filter {
        "FlateDecode" | "Fl" => predictor.undo(inflate(input, max)?),
        "ASCIIHexDecode" | "AHx" => {
            let end = input.iter().position(|c| *c == b'>');
            Some(from_hex(&input[..end.unwrap_or(input.len())]))
        }
        "ASCII85Decode" | "A85" => Some(ascii85(input)),
        "RunLengthDecode" | "RL" => run_length(input, max),
        _ => None,
    }
}

impl Predictor {
    /// Undoes the PNG predictors, which cross-reference and object streams use.
    fn undo(&self, input: Vec<u8>) -> Option<Vec<u8>> {
        if self.kind < 10 {
            return Some(input);
        }
        let pixel = self.colors.checked_mul(self.bits)?;
        let row = self.columns.checked_mul(pixel)?.checked_add(7)? / 8;
        let pixel = pixel.checked_add(7)? / 8;
        if row == 0 || row > 1 << 20 || pixel == 0 {
            return None;
        }
        let mut out: Vec<u8> = Vec::with_capacity(input.len());
        let zeros = vec![0; row];
        for line in input.chunks_exact(row + 1) {
            let start = out.len();
            for (i, packed) in line[1..].iter().enumerate() {
                let above = if start == 0 {
                    &zeros[..]
                } else {
                    &out[start - row..start]
                };
                let up = above[i];
                let (left, corner) = match i.checked_sub(pixel) {
                    Some(i) => (out[start + i], above[i]),
                    None => (0, 0),
                };
                let guess = match line[0] {
                    1 => left,
                    2 => up,
                    3 => ((u16::from(left) + u16::from(up)) / 2) as u8,
                    4 => paeth(left, up, corner),
                    _ => 0,
                };
                out.push(packed.wrapping_add(guess));
            }
        }
        Some(out)
    }
}

fn paeth(left: u8, up: u8, corner: u8) -> u8 {
    let guess = i16::from(left) + i16::from(up) - i16::from(corner);
    let far = |v: u8| (guess - i16::from(v)).abs();
    if far(left) <= far(up) && far(left) <= far(corner) {
        left
    } else if far(up) <= far(corner) {
        up
    } else {
        corner
    }
}

fn ascii85(input: &[u8]) -> Vec<u8> {
    let mut out = Vec::with_capacity(input.len() / 5 * 4);
    let mut group = [b'u'; 5];
    let mut count = 0;
    let mut flush = |group: &mut [u8; 5], count: usize| {
        let value = group.iter().fold(0u32, |value, c| {
            value.wrapping_mul(85).wrapping_add(u32::from(c - b'!'))
        });
        out.extend(&value.to_be_bytes()[..count - 1]);
        *group = [b'u'; 5];
    };
    for c in input {
        match c {
            b'~' => break,
            b'z' if count == 0 => {
                group = [b'!'; 5];
                flush(&mut group, 5);
            }
            b'!'..=b'u' => {
                group[count] = *c;
                count += 1;
                if count == 5 {
                    flush(&mut group, 5);
                    count = 0;
                }
            }
            _ => {}
        }
    }
    if count > 1 {
        flush(&mut group, count);
    }
    out
}

fn run_length(input: &[u8], max: usize) -> Option<Vec<u8>> {
    let mut out = Vec::new();
    let mut rest = input;
    while let [count, tail @ ..] = rest {
        let count = usize::from(*count);
        rest = match count {
            0..128 => {
                let (run, tail) = tail.split_at(tail.len().min(count + 1));
                out.extend_from_slice(run);
                tail
            }
            128 => break,
            _ => {
                let Some((byte, tail)) = tail.split_first() else {
                    break;
                };
                out.extend(std::iter::repeat_n(*byte, 257 - count));
                tail
            }
        };
        if out.len() > max {
            return None;
        }
    }
    Some(out)
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn each_packing_is_undone() {
        let none = Predictor {
            kind: 1,
            columns: 1,
            colors: 1,
            bits: 8,
        };
        let undo = |filter: &str, input: &[u8]| unpack(filter, &none, input, 1000);
        assert_eq!(undo("AHx", b"48 65 6C6c 6F>zz").unwrap(), b"Hello");
        assert_eq!(undo("A85", b"87cURD]i,\"Ebo80~>").unwrap(), b"Hello World!");
        assert_eq!(undo("A85", b"z").unwrap(), [0; 4]);
        assert_eq!(undo("RL", b"\x01ab\xfec\x80zz").unwrap(), b"abccc");
        assert_eq!(undo("LZWDecode", b"abc"), None);

        let rows = Predictor {
            kind: 12,
            columns: 3,
            colors: 1,
            bits: 8,
        };
        let packed = vec![1, 1, 1, 1, 2, 1, 1, 1, 4, 1, 0, 0];
        assert_eq!(
            rows.undo(packed).unwrap(),
            [1, 2, 3, 2, 3, 4, 3, 3, 4],
            "left, up and the nearest of three"
        );
    }

    #[test]
    fn deflate_is_undone_as_far_as_it_goes() {
        // "a" and a copy of 9 of it, in the fixed code, in zlib's wrapping.
        let packed = [0x78, 0x9c, 0x4b, 0x84, 0x03, 0x00];
        assert_eq!(inflate(&packed, 100).unwrap(), b"aaaaaaaaaa");
        assert_eq!(inflate(&packed, 5), None, "too long");
        let stored = [1, 5, 0, 0xfa, 0xff, b'H', b'e', b'l', b'l', b'o'];
        assert_eq!(inflate(&stored, 100).unwrap(), b"Hello");
        assert_eq!(inflate(&stored[..8], 100).unwrap(), b"Hel", "cut short");
        assert_eq!(inflate(&[7, 7, 7], 100), None);
    }
}
