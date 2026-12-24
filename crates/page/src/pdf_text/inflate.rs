//! Deflate (RFC 1951) in its zlib wrapping, for streams that may be broken: what came out before a stream
//! broke is kept, which the text of a page needs more than a checksum.

/// Codes up to this long are looked up at once.
const FAST: u32 = 9;

const LENGTHS: [(u16, u8); 29] = [
    (3, 0),
    (4, 0),
    (5, 0),
    (6, 0),
    (7, 0),
    (8, 0),
    (9, 0),
    (10, 0),
    (11, 1),
    (13, 1),
    (15, 1),
    (17, 1),
    (19, 2),
    (23, 2),
    (27, 2),
    (31, 2),
    (35, 3),
    (43, 3),
    (51, 3),
    (59, 3),
    (67, 4),
    (83, 4),
    (99, 4),
    (115, 4),
    (131, 5),
    (163, 5),
    (195, 5),
    (227, 5),
    (258, 0),
];

/// The order in which the lengths of the code for the lengths are sent.
const ORDER: [usize; 19] = [
    16, 17, 18, 0, 8, 7, 9, 6, 10, 5, 11, 4, 12, 3, 13, 2, 14, 1, 15,
];

/// `None` when nothing came out, or more than `max`.
pub(super) fn inflate(input: &[u8], max: usize) -> Option<Vec<u8>> {
    let zlib = matches!(input, [a, b, ..]
        if a & 0x0f == 8 && (u16::from(*a) << 8 | u16::from(*b)) % 31 == 0);
    let mut inflater = Inflater {
        input: if zlib { &input[2..] } else { input },
        bits: 0,
        count: 0,
        out: Vec::new(),
        max,
    };
    while let Some(false) = inflater.block() {}
    let out = inflater.out;
    (!out.is_empty() && out.len() <= max).then_some(out)
}

struct Inflater<'b> {
    input: &'b [u8],
    bits: u64,
    count: u32,
    out: Vec<u8>,
    max: usize,
}

impl Inflater<'_> {
    /// Has at least `n` bits ready when the input still has them.
    fn fill(&mut self, n: u32) {
        while self.count < n {
            let Some((byte, rest)) = self.input.split_first() else {
                return;
            };
            self.bits |= u64::from(*byte) << self.count;
            self.count += 8;
            self.input = rest;
        }
    }

    fn take(&mut self, n: u32) -> Option<u32> {
        self.fill(n);
        if self.count < n {
            return None;
        }
        let bits = self.bits & ((1 << n) - 1);
        self.bits >>= n;
        self.count -= n;
        Some(bits as u32)
    }

    /// Reads one block and says whether it was the last; `None` where the stream is broken or too long.
    fn block(&mut self) -> Option<bool> {
        let last = self.take(1)? == 1;
        match self.take(2)? {
            0 => self.stored()?,
            1 => {
                let mut lengths = [8u8; 288];
                lengths[144..256].fill(9);
                lengths[256..280].fill(7);
                self.codes(&Codes::of(&lengths)?, &Codes::of(&[5; 30])?)?;
            }
            2 => {
                let (literals, distances) = self.tables()?;
                self.codes(&literals, &distances)?;
            }
            _ => return None,
        }
        Some(last)
    }

    fn stored(&mut self) -> Option<()> {
        self.take(self.count % 8)?;
        let length = self.take(16)?;
        let check = self.take(16)?;
        if length != !check & 0xffff {
            return None;
        }
        for _ in 0..length {
            let byte = self.take(8)?;
            self.put(byte as u8)?;
        }
        Some(())
    }

    fn put(&mut self, byte: u8) -> Option<()> {
        self.out.push(byte);
        (self.out.len() <= self.max).then_some(())
    }

    fn tables(&mut self) -> Option<(Codes, Codes)> {
        let literals = self.take(5)? as usize + 257;
        let distances = self.take(5)? as usize + 1;
        let count = self.take(4)? as usize + 4;
        let mut lengths = [0u8; 19];
        for at in &ORDER[..count] {
            lengths[*at] = self.take(3)? as u8;
        }
        let codes = Codes::of(&lengths)?;
        let mut lengths: Vec<u8> = Vec::with_capacity(literals + distances);
        while lengths.len() < literals + distances {
            let (length, times) = match self.symbol(&codes)? {
                length @ 0..16 => (length as u8, 1),
                16 => (*lengths.last()?, 3 + self.take(2)?),
                17 => (0, 3 + self.take(3)?),
                _ => (0, 11 + self.take(7)?),
            };
            lengths.extend(std::iter::repeat_n(length, times as usize));
        }
        let (literals, rest) = lengths.split_at(literals);
        Some((Codes::of(literals)?, Codes::of(&rest[..distances])?))
    }

    fn symbol(&mut self, codes: &Codes) -> Option<u16> {
        self.fill(15);
        let fast = codes.fast[(self.bits & ((1 << FAST) - 1)) as usize];
        if fast != 0 {
            self.take(u32::from(fast >> 9))?;
            return Some(fast & 0x1ff);
        }
        let (mut code, mut first, mut index) = (0u32, 0u32, 0u32);
        for length in 1..16 {
            code |= self.take(1)?;
            let count = u32::from(codes.counts[length]);
            if code < first + count {
                return codes.symbols.get((index + code - first) as usize).copied();
            }
            index += count;
            first = (first + count) << 1;
            code <<= 1;
        }
        None
    }

    fn codes(&mut self, literals: &Codes, distances: &Codes) -> Option<()> {
        loop {
            let symbol = self.symbol(literals)?;
            match symbol {
                0..256 => self.put(symbol as u8)?,
                256 => return Some(()),
                _ => {
                    let (base, extra) = *LENGTHS.get(usize::from(symbol) - 257)?;
                    let length = usize::from(base) + self.take(extra.into())? as usize;
                    let distance = self.distance(distances)?;
                    let from = self.out.len().checked_sub(distance)?;
                    for at in from..from + length {
                        self.put(self.out[at])?;
                    }
                }
            }
        }
    }

    fn distance(&mut self, codes: &Codes) -> Option<usize> {
        let symbol = u32::from(self.symbol(codes)?);
        if symbol < 4 {
            return Some(symbol as usize + 1);
        }
        if symbol > 29 {
            return None;
        }
        let extra = symbol / 2 - 1;
        Some((((2 + symbol % 2) << extra) + 1 + self.take(extra)?) as usize)
    }
}

/// A Huffman code: how many codes each length has, and the symbols in the order of their codes.
struct Codes {
    counts: [u16; 16],
    symbols: Vec<u16>,
    /// By the next bits: the length of the code times 512, and its symbol; 0 for a longer code.
    fast: Vec<u16>,
}

impl Codes {
    fn of(lengths: &[u8]) -> Option<Codes> {
        let mut counts = [0u16; 16];
        for length in lengths {
            counts[usize::from(*length)] += 1;
        }
        counts[0] = 0;
        let mut offsets = [0u16; 16];
        let mut codes = [0u32; 16];
        let mut left = 1i32;
        for length in 1..16 {
            left = left * 2 - i32::from(counts[length]);
            if left < 0 {
                return None; // more codes than there is room for
            }
            offsets[length] = offsets[length - 1] + counts[length - 1];
            codes[length] = (codes[length - 1] + u32::from(counts[length - 1])) << 1;
        }
        let mut symbols = vec![0; lengths.len()];
        let mut fast = vec![0; 1 << FAST];
        for (symbol, length) in lengths.iter().enumerate().filter(|(_, l)| **l != 0) {
            let long = usize::from(*length);
            symbols[usize::from(offsets[long])] = symbol as u16;
            offsets[long] += 1;
            let code = codes[long];
            codes[long] += 1;
            let length = u32::from(*length);
            if length <= FAST {
                let reversed = code.reverse_bits() >> (32 - length);
                for at in (reversed..1 << FAST).step_by(1 << length) {
                    fast[at as usize] = (length as u16) << 9 | symbol as u16;
                }
            }
        }
        Some(Codes {
            counts,
            symbols,
            fast,
        })
    }
}
