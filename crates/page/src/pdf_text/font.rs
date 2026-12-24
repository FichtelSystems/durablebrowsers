//! What the codes of a shown text mean, and how far each moves the pen.

use std::collections::HashMap;

use super::document::Document;
use super::encoding::{Encoding, glyph, mac_roman, win_ansi};
use super::lexer::{Dict, Lexer, Value};

/// The most codes a map has.
const CODES: usize = 1 << 17;
/// The longest text of one code, in characters.
const LONGEST: usize = 16;

#[derive(Default)]
pub(super) struct Font {
    texts: HashMap<u32, String>,
    /// How many bytes a code has, by its first; `None` for one byte each.
    lengths: Option<Box<[u8; 256]>>,
    encoding: Option<Encoding>,
    /// In thousandths of the size.
    widths: HashMap<u32, f64>,
    width: f64,
}

pub(super) struct Glyph<'f> {
    pub(super) text: GlyphText<'f>,
    pub(super) width: f64,
    /// A space of one byte, which the spacing of words widens.
    pub(super) space: bool,
}

pub(super) enum GlyphText<'f> {
    Known(&'f str),
    Letter(char),
    /// A control code, which shows nothing.
    Silent,
    /// Neither a map nor an encoding knows it.
    Unread,
}

impl Font {
    pub(super) fn plain() -> Font {
        Font {
            encoding: Some(win_ansi()),
            width: 500.0,
            ..Font::default()
        }
    }

    pub(super) fn of(document: &Document<'_>, value: &Value) -> Font {
        let Some(dict) = document.dict(value) else {
            return Font::plain();
        };
        let mut font = Font {
            width: 500.0,
            ..Font::default()
        };
        if let Some(map) = document.data(dict.get("ToUnicode")) {
            font.map(&map);
        }
        if document.get(dict, "Subtype").name() == Some("Type0") {
            font.width = 1000.0;
            let inner = document.get(dict, "DescendantFonts").array().first();
            if let Some(inner) = inner.and_then(|inner| document.dict(inner)) {
                let width = document.number(inner.get("DW"));
                if width > 0.0 {
                    font.width = width;
                }
                font.composite_widths(document, document.get(inner, "W").array());
            }
            // Identity-H and the other encodings of two bytes; one of a single byte is rare.
            font.lengths.get_or_insert_with(|| Box::new([2; 256]));
            return font;
        }
        font.encoding = Some(encoding(document, dict));
        let first = document.number(dict.get("FirstChar")) as u32;
        let widths = document.get(dict, "Widths").array();
        for (code, width) in (first..).zip(widths.iter().take(CODES)) {
            font.widths.insert(code, document.number(width));
        }
        if let Some(described) = document.dict(dict.get("FontDescriptor")) {
            let width = document.number(described.get("MissingWidth"));
            if width > 0.0 {
                font.width = width;
            }
        }
        font
    }

    /// The widths of a composite font: `first [w w w]` or `first last w`.
    fn composite_widths(&mut self, document: &Document<'_>, mut entries: &[Value]) {
        while let [first, second, rest @ ..] = entries {
            if self.widths.len() >= CODES {
                return;
            }
            let first = document.number(first) as u32;
            if let Value::Array(widths) = document.resolve(second) {
                for (code, width) in (first..).zip(widths.iter().take(CODES)) {
                    self.widths.insert(code, document.number(width));
                }
                entries = rest;
                continue;
            }
            let [width, rest @ ..] = rest else { return };
            let last = document.number(second) as u32;
            if last >= first && last - first < 1 << 16 {
                let width = document.number(width);
                self.widths.extend((first..=last).map(|code| (code, width)));
            }
            entries = rest;
        }
    }

    /// Reads a ToUnicode map: how long the codes are and the text of each.
    fn map(&mut self, map: &[u8]) {
        let mut lexer = Lexer::new(map, 0);
        let mut mode = String::new();
        let mut entry: Vec<Value> = Vec::new();
        while self.texts.len() < CODES {
            match lexer.object(false) {
                None => return,
                Some(Value::Word(word)) => {
                    if word.starts_with("begin") || word.starts_with("end") {
                        mode = word;
                    }
                    entry.clear();
                    continue;
                }
                Some(value) => entry.push(value),
            }
            let full = match mode.as_str() {
                "begincodespacerange" | "beginbfchar" => 2,
                "beginbfrange" => 3,
                _ => 1,
            };
            if entry.len() == full {
                self.entry(&mode, &entry);
                entry.clear();
            }
        }
    }

    fn entry(&mut self, mode: &str, entry: &[Value]) {
        let (Some(Value::Text(low)), Some(Value::Text(high))) = (entry.first(), entry.get(1))
        else {
            return;
        };
        if low.is_empty() || low.len() > 4 {
            return;
        }
        if mode == "beginbfchar" {
            self.texts.insert(code(low), utf16(high));
            return;
        }
        if high.len() != low.len() {
            return;
        }
        if mode == "begincodespacerange" {
            let lengths = self.lengths.get_or_insert_with(|| Box::new([1; 256]));
            for first in low[0]..=high[0] {
                lengths[usize::from(first)] = low.len() as u8;
            }
            return;
        }
        let codes = code(low)..=code(high);
        if codes.is_empty() || codes.end() - codes.start() > 1 << 16 {
            return;
        }
        match &entry[2] {
            Value::Text(text) => {
                let mut text: Vec<char> = utf16(text).chars().collect();
                let Some(last) = text.pop() else { return };
                let begin = String::from_iter(text);
                for (i, code) in codes.enumerate() {
                    if let Some(c) = char::from_u32(u32::from(last) + i as u32) {
                        self.texts.insert(code, format!("{begin}{c}"));
                    }
                }
            }
            Value::Array(texts) => {
                for (code, text) in codes.zip(texts) {
                    if let Value::Text(text) = text {
                        self.texts.insert(code, utf16(text));
                    }
                }
            }
            _ => {}
        }
    }

    /// The codes of a shown text.
    pub(super) fn glyphs<'f>(&'f self, mut text: &'f [u8]) -> impl Iterator<Item = Glyph<'f>> {
        std::iter::from_fn(move || {
            let first = usize::from(*text.first()?);
            let length = self.lengths.as_ref().map_or(1, |l| l[first].max(1));
            let (bytes, rest) = text.split_at(text.len().min(length.into()));
            text = rest;
            let one = bytes.len() == 1;
            let code = code(bytes);
            let letter = || {
                let encoding = self.encoding.as_ref()?;
                *encoding.get(code as usize)?
            };
            Some(Glyph {
                width: self.widths.get(&code).copied().unwrap_or(self.width),
                space: one && code == 32,
                text: match self.texts.get(&code).filter(|text| !text.is_empty()) {
                    Some(text) => GlyphText::Known(text),
                    None => match letter() {
                        Some(letter) => GlyphText::Letter(letter),
                        None if one && code < 32 => GlyphText::Silent,
                        None => GlyphText::Unread,
                    },
                },
            })
        })
    }
}

fn encoding(document: &Document<'_>, font: &Dict) -> Encoding {
    let base = |name: Option<&str>| match name {
        Some("MacRomanEncoding") => mac_roman(),
        _ => win_ansi(),
    };
    let named = document.get(font, "Encoding");
    let Value::Dict(own) = named else {
        return base(named.name());
    };
    let mut encoding = base(document.get(own, "BaseEncoding").name());
    let mut code = 0usize;
    for value in document.get(own, "Differences").array() {
        match document.resolve(value) {
            Value::Num(number) => code = *number as usize,
            Value::Name(name) => {
                if let Some(place) = encoding.get_mut(code) {
                    *place = glyph(name);
                }
                code = code.saturating_add(1);
            }
            _ => {}
        }
    }
    encoding
}

fn code(bytes: &[u8]) -> u32 {
    bytes
        .iter()
        .fold(0, |code, byte| code << 8 | u32::from(*byte))
}

fn utf16(bytes: &[u8]) -> String {
    if let [one] = bytes {
        return char::from(*one).into();
    }
    let (pairs, _) = bytes.as_chunks::<2>();
    let units = pairs.iter().map(|pair| u16::from_be_bytes(*pair));
    char::decode_utf16(units)
        .take(LONGEST)
        .map(|c| c.unwrap_or(char::REPLACEMENT_CHARACTER))
        .collect()
}
