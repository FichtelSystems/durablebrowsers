//! The objects of a PDF, read from bytes that may be anything.

const DEEPEST: u32 = 64;
/// The most values one object is made of.
const VALUES: u32 = 1 << 20;
const LONGEST_TEXT: usize = 1 << 20;

#[derive(Clone, Debug, PartialEq)]
pub(super) enum Value {
    Null,
    Bool,
    Num(f64),
    Name(String),
    Text(Vec<u8>),
    Array(Vec<Value>),
    Dict(Dict),
    /// A dictionary with bytes after it, which begin there in the file.
    Stream(Dict, usize),
    /// The number of another object.
    Ref(u32),
    /// An operator of a page's content, or a word like `obj`.
    Word(String),
}

impl Value {
    pub(super) fn name(&self) -> Option<&str> {
        match self {
            Value::Name(name) => Some(name),
            _ => None,
        }
    }

    pub(super) fn array(&self) -> &[Value] {
        match self {
            Value::Array(values) => values,
            _ => &[],
        }
    }
}

#[derive(Clone, Debug, Default, PartialEq)]
pub(super) struct Dict(Vec<(String, Value)>);

impl Dict {
    pub(super) fn get(&self, key: &str) -> &Value {
        let found = self.0.iter().rev().find(|(k, _)| k == key);
        found.map_or(&Value::Null, |(_, value)| value)
    }
}

pub(super) struct Lexer<'b> {
    pub(super) bytes: &'b [u8],
    pub(super) at: usize,
    depth: u32,
    left: u32,
}

pub(super) fn is_space(c: u8) -> bool {
    matches!(c, b' ' | b'\n' | b'\r' | b'\t' | 0x0c | 0)
}

fn is_delimiter(c: u8) -> bool {
    matches!(
        c,
        b'(' | b')' | b'<' | b'>' | b'[' | b']' | b'{' | b'}' | b'/' | b'%'
    )
}

fn hex(c: u8) -> Option<u8> {
    char::from(c).to_digit(16).map(|d| d as u8)
}

impl<'b> Lexer<'b> {
    pub(super) fn new(bytes: &'b [u8], at: usize) -> Lexer<'b> {
        Lexer {
            bytes,
            at,
            depth: 0,
            left: VALUES,
        }
    }

    pub(super) fn peek(&self) -> Option<u8> {
        self.bytes.get(self.at).copied()
    }

    fn next(&mut self) -> Option<u8> {
        let c = self.peek()?;
        self.at += 1;
        Some(c)
    }

    pub(super) fn rest(&self) -> &'b [u8] {
        self.bytes.get(self.at..).unwrap_or_default()
    }

    /// Passes over space and comments.
    pub(super) fn skip(&mut self) {
        while let Some(c) = self.peek() {
            if c == b'%' {
                while self.peek().is_some_and(|c| c != b'\n' && c != b'\r') {
                    self.at += 1;
                }
            } else if is_space(c) {
                self.at += 1;
            } else {
                return;
            }
        }
    }

    fn word(&mut self) -> &'b [u8] {
        let word = self.rest();
        let end = word.iter().position(|c| is_space(*c) || is_delimiter(*c));
        let word = &word[..end.unwrap_or(word.len())];
        self.at += word.len();
        word
    }

    /// How many values were read by this lexer's last [`object`](Lexer::object).
    pub(super) fn used(&self) -> usize {
        (VALUES - self.left) as usize
    }

    /// The next object; `None` at the end, or where nothing can be read. `refs` says whether `1 0 R` is a
    /// reference, as it is outside of a page's content.
    pub(super) fn object(&mut self, refs: bool) -> Option<Value> {
        (self.depth, self.left) = (0, VALUES);
        self.value(refs)
    }

    fn value(&mut self, refs: bool) -> Option<Value> {
        self.left = self.left.checked_sub(1)?;
        self.skip();
        let c = self.peek()?;
        Some(match c {
            b'/' => {
                self.at += 1;
                Value::Name(unescaped(self.word()))
            }
            b'(' => Value::Text(self.literal()),
            b'<' if self.bytes.get(self.at + 1) == Some(&b'<') => {
                self.at += 2;
                Value::Dict(self.nested(|lexer| lexer.dict(refs))?)
            }
            b'<' => Value::Text(self.hex_text()),
            b'[' => {
                self.at += 1;
                Value::Array(self.nested(|lexer| lexer.array(refs))?)
            }
            b']' | b'>' | b')' | b'{' | b'}' => {
                self.at += 1;
                Value::Word(char::from(c).into())
            }
            b'+' | b'-' | b'.' | b'0'..=b'9' => {
                let word = self.word();
                // A broken number counts as zero, as in other readers.
                let text = std::str::from_utf8(word).unwrap_or_default();
                let whole: Option<u32> = text.parse().ok();
                if let Some(number) = whole.filter(|_| refs && self.reference()) {
                    return Some(Value::Ref(number));
                }
                Value::Num(text.parse().unwrap_or(0.0))
            }
            _ => match self.word() {
                b"true" | b"false" => Value::Bool,
                b"null" => Value::Null,
                word => Value::Word(String::from_utf8_lossy(word).into_owned()),
            },
        })
    }

    fn nested<T>(&mut self, read: impl FnOnce(&mut Self) -> Option<T>) -> Option<T> {
        self.depth += 1;
        let read = if self.depth > DEEPEST {
            None
        } else {
            read(self)
        };
        self.depth -= 1;
        read
    }

    /// Reads `0 R` after an object's number; what is not that stays unread.
    fn reference(&mut self) -> bool {
        let before = self.at;
        self.skip();
        let generation = self.word();
        if !generation.is_empty() && generation.iter().all(u8::is_ascii_digit) {
            self.skip();
            if self.word() == b"R" {
                return true;
            }
        }
        self.at = before;
        false
    }

    fn array(&mut self, refs: bool) -> Option<Vec<Value>> {
        let mut values = Vec::new();
        loop {
            self.skip();
            if self.peek()? == b']' {
                self.at += 1;
                return Some(values);
            }
            values.push(self.value(refs)?);
        }
    }

    fn dict(&mut self, refs: bool) -> Option<Dict> {
        let mut dict = Dict::default();
        loop {
            self.skip();
            if self.rest().starts_with(b">>") {
                self.at += 2;
                return Some(dict);
            }
            // A broken entry is passed over.
            if let Value::Name(key) = self.value(refs)? {
                dict.0.push((key, self.value(refs)?));
            }
        }
    }

    fn literal(&mut self) -> Vec<u8> {
        self.at += 1;
        let mut out = Vec::new();
        let mut depth = 1;
        while let Some(mut c) = self.next() {
            match c {
                b'(' => depth += 1,
                b')' => {
                    depth -= 1;
                    if depth == 0 {
                        break;
                    }
                }
                b'\\' => match self.escape() {
                    Some(escaped) => c = escaped,
                    None => continue,
                },
                _ => {}
            }
            out.push(c);
            if out.len() == LONGEST_TEXT {
                break;
            }
        }
        out
    }

    /// The character after a backslash; `None` for a line that goes on.
    fn escape(&mut self) -> Option<u8> {
        Some(match self.next()? {
            b'n' => b'\n',
            b'r' => b'\r',
            b't' => b'\t',
            b'b' => 8,
            b'f' => 12,
            b'\r' => {
                if self.peek() == Some(b'\n') {
                    self.at += 1;
                }
                return None;
            }
            b'\n' => return None,
            c @ b'0'..=b'7' => {
                let mut value = u32::from(c - b'0');
                for _ in 0..2 {
                    let Some(c @ b'0'..=b'7') = self.peek() else {
                        break;
                    };
                    value = value * 8 + u32::from(c - b'0');
                    self.at += 1;
                }
                value as u8
            }
            c => c,
        })
    }

    fn hex_text(&mut self) -> Vec<u8> {
        self.at += 1;
        let digits = self.rest();
        let end = digits
            .iter()
            .take(2 * LONGEST_TEXT)
            .position(|c| *c == b'>');
        let end = end.unwrap_or(digits.len().min(2 * LONGEST_TEXT));
        self.at = (self.at + end + 1).min(self.bytes.len());
        from_hex(&digits[..end])
    }
}

/// The bytes that pairs of digits stand for; a last one alone is the higher half.
pub(super) fn from_hex(digits: &[u8]) -> Vec<u8> {
    let mut out = Vec::with_capacity(digits.len() / 2);
    let mut high = None;
    for digit in digits.iter().filter_map(|c| hex(*c)) {
        match high.take() {
            Some(high) => out.push(high << 4 | digit),
            None => high = Some(digit),
        }
    }
    out.extend(high.map(|high| high << 4));
    out
}

fn unescaped(word: &[u8]) -> String {
    let mut out = Vec::with_capacity(word.len());
    let mut at = 0;
    while at < word.len() {
        let digit = |i: usize| word.get(i).and_then(|c| hex(*c));
        if word[at] == b'#'
            && let (Some(high), Some(low)) = (digit(at + 1), digit(at + 2))
        {
            out.push(high << 4 | low);
            at += 3;
        } else {
            out.push(word[at]);
            at += 1;
        }
    }
    String::from_utf8_lossy(&out).into_owned()
}
